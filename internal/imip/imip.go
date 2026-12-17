// Package imip implements the subset of iMIP needed by MailGo:
// extracting text/calendar parts from mail, exposing event invitations to the
// WebUI, and building RFC 5546 METHOD:REPLY messages.
package imip

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"mail_go/internal/mailutil"
	"mail_go/internal/tzutil"

	"github.com/emersion/go-ical"
	gomail "github.com/emersion/go-message/mail"
	"github.com/google/uuid"
)

// Parts is the decoded MIME content relevant to calendar invitations.
type Parts struct {
	TextBody       string
	HTMLBody       string
	CalendarText   string
	CalendarMethod string
	HasCalendar    bool
}

// Address is a calendar user address.
type Address struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Attendee is an ATTENDEE property with its participation status.
type Attendee struct {
	Address
	PartStat string `json:"partstat,omitempty"`
	Role     string `json:"role,omitempty"`
}

// Invitation is the WebUI-facing summary of an iMIP VEVENT.
type Invitation struct {
	Method      string     `json:"method"`
	UID         string     `json:"uid"`
	Sequence    int        `json:"sequence"`
	Summary     string     `json:"summary"`
	Description string     `json:"description,omitempty"`
	Location    string     `json:"location"`
	Start       string     `json:"start"`
	End         string     `json:"end"`
	AllDay      bool       `json:"all_day"`
	Organizer   *Address   `json:"organizer,omitempty"`
	Attendees   []Attendee `json:"attendees,omitempty"`
	Attendee    *Attendee  `json:"attendee,omitempty"`
	CanRespond  bool       `json:"can_respond"`
	CanRemove   bool       `json:"can_remove,omitempty"`
	EventETag   string     `json:"event_etag,omitempty"`
	EventTitle  string     `json:"event_title,omitempty"`
	Cancelled   bool       `json:"cancelled"`
	Response    string     `json:"response,omitempty"`
	// CalendarText is the original VCALENDAR, used when importing the event
	// into the user's calendar or when building a reply.
	CalendarText     string `json:"-"`
	SingleOccurrence bool   `json:"-"`
	ValidSequence    bool   `json:"-"`
}

// ExtractParts reads text/plain, text/html and text/calendar parts from raw
// mail. It deliberately does not fall back to the raw message: callers can
// still show a minimal mail body plus the invitation card for calendar-only
// messages instead of leaking MIME headers into the UI.
func ExtractParts(raw []byte) (*Parts, error) {
	mr, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("parse MIME message: %w", err)
	}
	parts := &Parts{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return parts, fmt.Errorf("read MIME part: %w", err)
		}
		contentType, params := partContentType(part)
		if contentType == "" {
			continue
		}
		data, readErr := io.ReadAll(part.Body)
		if readErr != nil {
			return parts, fmt.Errorf("read MIME body: %w", readErr)
		}
		charset := params["charset"]
		switch {
		case strings.HasPrefix(contentType, "text/plain"):
			parts.TextBody = mailutil.DecodeCharset(data, charset)
		case strings.HasPrefix(contentType, "text/html"):
			parts.HTMLBody = mailutil.DecodeCharset(data, charset)
		case strings.HasPrefix(contentType, "text/calendar"):
			if !parts.HasCalendar {
				parts.CalendarText = mailutil.DecodeCharset(data, charset)
				parts.CalendarMethod = strings.ToUpper(strings.TrimSpace(params["method"]))
				parts.HasCalendar = true
			}
		}
	}
	return parts, nil
}

func partContentType(part *gomail.Part) (string, map[string]string) {
	switch h := part.Header.(type) {
	case *gomail.InlineHeader:
		contentType, params, _ := h.ContentType()
		return strings.ToLower(contentType), params
	case *gomail.AttachmentHeader:
		contentType, params, _ := h.ContentType()
		return strings.ToLower(contentType), params
	}
	return "", nil
}

// BuildInvitation parses the text/calendar part of parts and resolves the
// attendee matching mailbox. It returns (nil, nil) when there is no calendar
// part.
func BuildInvitation(parts *Parts, mailbox string) (*Invitation, error) {
	if parts == nil || !parts.HasCalendar {
		return nil, nil
	}
	cal, err := ical.NewDecoder(strings.NewReader(parts.CalendarText)).Decode()
	if err != nil {
		return nil, fmt.Errorf("parse iCalendar: %w", err)
	}
	event := findEvent(cal)
	if event == nil {
		return nil, errors.New("iCalendar has no VEVENT")
	}

	method, _ := cal.Props.Text(ical.PropMethod)
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = parts.CalendarMethod
	}
	status, _ := event.Props.Text(ical.PropStatus)
	status = strings.ToUpper(strings.TrimSpace(status))
	if method == "" {
		if status == "CANCELLED" {
			method = "CANCEL"
		} else {
			method = "REQUEST"
		}
	}

	uid, _ := event.Props.Text(ical.PropUID)
	uid = strings.TrimSpace(uid)
	summary, _ := event.Props.Text(ical.PropSummary)
	description, _ := event.Props.Text(ical.PropDescription)
	location, _ := event.Props.Text(ical.PropLocation)
	sequence := 0
	validSequence := true
	if seqProp := event.Props.Get(ical.PropSequence); seqProp != nil {
		if parsed, err := strconv.Atoi(strings.TrimSpace(seqProp.Value)); err == nil && parsed >= 0 && len(event.Props.Values(ical.PropSequence)) == 1 {
			sequence = parsed
		} else {
			validSequence = false
		}
	}

	var organizer *Address
	if organizers := event.Props.Values(ical.PropOrganizer); len(organizers) == 1 {
		organizer = firstCalendarAddress(organizers)
	}
	attendees := calendarAttendees(event.Props.Values(ical.PropAttendee))
	matched := matchAttendee(attendees, mailbox)

	start, end, allDay, _ := eventTimes(event)

	inv := &Invitation{
		Method:           method,
		UID:              uid,
		Sequence:         sequence,
		Summary:          summary,
		Description:      description,
		Location:         location,
		Start:            start,
		End:              end,
		AllDay:           allDay,
		Organizer:        organizer,
		Attendees:        attendees,
		Attendee:         matched,
		CanRespond:       false,
		Cancelled:        method == "CANCEL" || status == "CANCELLED",
		CalendarText:     parts.CalendarText,
		SingleOccurrence: event.Props.Get("RECURRENCE-ID") != nil,
		ValidSequence:    validSequence,
	}
	if method == "REQUEST" && !inv.Cancelled && matched != nil && organizer != nil && uid != "" &&
		!strings.EqualFold(strings.TrimSpace(mailbox), organizer.Email) {
		inv.CanRespond = true
	}
	return inv, nil
}

func findEvent(cal *ical.Calendar) *ical.Component {
	if cal == nil || cal.Component == nil {
		return nil
	}
	var first *ical.Component
	for _, child := range cal.Children {
		if !strings.EqualFold(child.Name, ical.CompEvent) {
			continue
		}
		if first == nil {
			first = child
		}
		if child.Props.Get("RECURRENCE-ID") == nil {
			return child
		}
	}
	return first
}

func calendarAttendees(props []ical.Prop) []Attendee {
	out := make([]Attendee, 0, len(props))
	for i := range props {
		prop := &props[i]
		addr, ok := calendarAddress(prop)
		if !ok {
			continue
		}
		out = append(out, Attendee{
			Address:  addr,
			PartStat: strings.ToUpper(strings.TrimSpace(prop.Params.Get(ical.ParamParticipationStatus))),
			Role:     prop.Params.Get(ical.ParamRole),
		})
	}
	return out
}

func firstCalendarAddress(props []ical.Prop) *Address {
	for i := range props {
		if addr, ok := calendarAddress(&props[i]); ok {
			return &addr
		}
	}
	return nil
}

func matchAttendee(attendees []Attendee, mailbox string) *Attendee {
	mailbox = strings.TrimSpace(mailbox)
	if mailbox == "" {
		return nil
	}
	for i := range attendees {
		if strings.EqualFold(attendees[i].Email, mailbox) {
			matched := attendees[i]
			return &matched
		}
	}
	return nil
}

func calendarAddress(prop *ical.Prop) (Address, bool) {
	if prop == nil {
		return Address{}, false
	}
	value := strings.TrimSpace(prop.Value)
	if len(value) >= 7 && strings.EqualFold(value[:7], "mailto:") {
		value = value[7:]
	}
	if query := strings.IndexByte(value, '?'); query >= 0 {
		value = value[:query]
	}
	addr, err := mail.ParseAddress(value)
	if err != nil {
		return Address{}, false
	}
	address := strings.TrimSpace(addr.Address)
	if address == "" || !strings.Contains(address, "@") {
		return Address{}, false
	}
	return Address{
		Name:  decodeCalendarParam(prop.Params.Get(ical.ParamCommonName)),
		Email: address,
	}, true
}

// decodeCalendarParam decodes RFC 6868 parameter escapes used by iCalendar.
func decodeCalendarParam(value string) string {
	if value == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '^' || i+1 >= len(value) {
			b.WriteByte(value[i])
			continue
		}
		switch value[i+1] {
		case '^':
			b.WriteByte('^')
		case 'n', 'N':
			b.WriteByte('\n')
		case '\'':
			b.WriteByte('"')
		default:
			b.WriteByte(value[i])
			b.WriteByte(value[i+1])
		}
		i++
	}
	return b.String()
}

// eventTimes returns start/end in RFC 3339 UTC (or YYYY-MM-DD for all-day
// events), resolving Windows TZIDs such as "China Standard Time".
func eventTimes(comp *ical.Component) (start, end string, allDay bool, err error) {
	startProp := comp.Props.Get(ical.PropDateTimeStart)
	if startProp == nil {
		return "", "", false, nil
	}
	startTime, allDay, err := parseICalDateTime(startProp)
	if err != nil {
		return "", "", allDay, err
	}
	endTime := startTime
	if endProp := comp.Props.Get(ical.PropDateTimeEnd); endProp != nil {
		parsed, _, parseErr := parseICalDateTime(endProp)
		if parseErr == nil {
			endTime = parsed
		}
	} else if durProp := comp.Props.Get(ical.PropDuration); durProp != nil {
		if duration, durErr := durProp.Duration(); durErr == nil {
			endTime = startTime.Add(duration)
		}
	} else if allDay {
		endTime = startTime.Add(24 * time.Hour)
	}
	if allDay {
		return startTime.Format("2006-01-02"), endTime.Format("2006-01-02"), true, nil
	}
	return startTime.UTC().Format(time.RFC3339), endTime.UTC().Format(time.RFC3339), false, nil
}

func parseICalDateTime(prop *ical.Prop) (time.Time, bool, error) {
	if prop == nil {
		return time.Time{}, false, errors.New("missing date-time property")
	}
	if prop.ValueType() == ical.ValueDate || len(strings.TrimSpace(prop.Value)) == 8 {
		t, err := time.ParseInLocation("20060102", strings.TrimSpace(prop.Value), time.UTC)
		return t, true, err
	}
	value := strings.TrimSpace(prop.Value)
	if strings.HasSuffix(value, "Z") {
		t, err := time.Parse("20060102T150405Z", value)
		return t, false, err
	}
	loc := time.UTC
	if tzid := strings.TrimSpace(prop.Params.Get(ical.ParamTimezoneID)); tzid != "" {
		resolved, err := tzutil.Location(tzid)
		if err != nil {
			return time.Time{}, false, err
		}
		loc = resolved
	}
	t, err := time.ParseInLocation("20060102T150405", value, loc)
	return t, false, err
}

// ReplySubject returns the subject for a reply email, preserving thread
// continuity while falling back to the event summary.
func ReplySubject(original, summary string) string {
	subject := sanitizeHeader(original)
	if subject == "" {
		subject = sanitizeHeader(summary)
	}
	if subject == "" {
		subject = "Calendar invitation"
	}
	if !strings.HasPrefix(strings.ToLower(subject), "re:") {
		subject = "Re: " + subject
	}
	return subject
}

// ReplyInput holds the envelope/thread fields for an iMIP REPLY.
type ReplyInput struct {
	From       Address
	Subject    string
	InReplyTo  string
	References string
	PartStat   string
}

// BuildReply builds an RFC 5546 METHOD:REPLY iMIP email. It returns the new
// Message-ID, the raw RFC 5322 message, and the human-readable body.
func BuildReply(inv *Invitation, in ReplyInput) (messageID, raw, text string, err error) {
	if inv == nil {
		return "", "", "", errors.New("missing invitation")
	}
	if inv.Method != "REQUEST" {
		return "", "", "", errors.New("only REQUEST invitations can be answered")
	}
	if inv.Organizer == nil || inv.Attendee == nil || inv.UID == "" {
		return "", "", "", errors.New("invitation is missing organizer, attendee, or UID")
	}
	partStat := strings.ToUpper(strings.TrimSpace(in.PartStat))
	switch partStat {
	case "ACCEPTED", "TENTATIVE", "DECLINED":
	default:
		return "", "", "", errors.New("invalid participation status")
	}
	if _, err := mail.ParseAddress(in.From.Email); err != nil {
		return "", "", "", fmt.Errorf("invalid reply sender: %w", err)
	}
	if _, err := mail.ParseAddress(inv.Organizer.Email); err != nil {
		return "", "", "", fmt.Errorf("invalid organizer address: %w", err)
	}
	original, err := ical.NewDecoder(strings.NewReader(inv.CalendarText)).Decode()
	if err != nil {
		return "", "", "", fmt.Errorf("parse original invitation: %w", err)
	}
	originalEvent := findEvent(original)
	if originalEvent == nil {
		return "", "", "", errors.New("original invitation has no VEVENT")
	}

	replyCal := ical.NewCalendar()
	replyCal.Props.SetText(ical.PropVersion, "2.0")
	replyCal.Props.SetText(ical.PropProductID, "-//MailGo//iMIP Reply//EN")
	replyCal.Props.SetText(ical.PropMethod, "REPLY")
	replyEvent := ical.NewEvent()
	replyEvent.Props.SetText(ical.PropUID, inv.UID)
	seqProp := ical.NewProp(ical.PropSequence)
	seqProp.Value = strconv.Itoa(inv.Sequence)
	replyEvent.Props.Set(seqProp)
	replyEvent.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())

	if organizerProp := originalEvent.Props.Get(ical.PropOrganizer); organizerProp != nil {
		copied := copyProp(*organizerProp)
		replyEvent.Props.Set(&copied)
	} else {
		organizerProp := ical.NewProp(ical.PropOrganizer)
		if name := sanitizeParam(inv.Organizer.Name); name != "" {
			organizerProp.Params.Set(ical.ParamCommonName, name)
		}
		organizerProp.Value = "mailto:" + inv.Organizer.Email
		replyEvent.Props.Set(organizerProp)
	}

	attendeeProp := ical.NewProp(ical.PropAttendee)
	attendeeProp.Params.Set(ical.ParamParticipationStatus, partStat)
	if name := sanitizeParam(inv.Attendee.Name); name != "" {
		attendeeProp.Params.Set(ical.ParamCommonName, name)
	}
	attendeeProp.Value = "mailto:" + inv.Attendee.Email
	replyEvent.Props.Set(attendeeProp)

	if summaryProp := originalEvent.Props.Get(ical.PropSummary); summaryProp != nil {
		copied := copyProp(*summaryProp)
		replyEvent.Props.Set(&copied)
	} else if inv.Summary != "" {
		replyEvent.Props.SetText(ical.PropSummary, inv.Summary)
	}
	for _, name := range []string{ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropLocation} {
		if prop := originalEvent.Props.Get(name); prop != nil {
			copied := copyProp(*prop)
			replyEvent.Props.Set(&copied)
		}
	}
	if recurrenceProp := originalEvent.Props.Get("RECURRENCE-ID"); recurrenceProp != nil {
		copied := copyProp(*recurrenceProp)
		replyEvent.Props.Set(&copied)
	}
	for _, child := range original.Children {
		if child.Name == ical.CompTimezone {
			replyCal.Children = append(replyCal.Children, child)
		}
	}
	replyCal.Children = append(replyCal.Children, replyEvent.Component)

	var calendarBuf bytes.Buffer
	if err := ical.NewEncoder(&calendarBuf).Encode(replyCal); err != nil {
		return "", "", "", fmt.Errorf("encode reply calendar: %w", err)
	}

	label := map[string]string{
		"ACCEPTED":  "Accepted",
		"TENTATIVE": "Tentative",
		"DECLINED":  "Declined",
	}[partStat]
	summary := strings.TrimSpace(inv.Summary)
	if summary == "" {
		summary = "Calendar invitation"
	}
	text = label + ": " + summary

	now := time.Now()
	subject := ReplySubject(in.Subject, inv.Summary)

	messageID = fmt.Sprintf("<%s@%s>", uuid.NewString(), senderDomain(in.From.Email))
	boundary := "----=_Invite_" + uuid.NewString()
	var b strings.Builder
	b.WriteString("From: " + formatAddress(in.From) + "\r\n")
	b.WriteString("To: " + formatAddress(Address{Name: inv.Organizer.Name, Email: inv.Organizer.Email}) + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", sanitizeHeader(subject)) + "\r\n")
	b.WriteString("Date: " + now.Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + messageID + "\r\n")
	if inReplyTo := sanitizeHeader(in.InReplyTo); inReplyTo != "" {
		b.WriteString("In-Reply-To: " + inReplyTo + "\r\n")
	}
	if references := sanitizeHeader(in.References); references != "" {
		b.WriteString("References: " + references + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n")
	b.WriteString("\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	b.WriteString(wrapBase64([]byte(text)))
	b.WriteString("\r\n--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/calendar; charset=utf-8; method=REPLY\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	b.WriteString(wrapBase64(calendarBuf.Bytes()))
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return messageID, b.String(), text, nil
}

// RequestInput holds the event fields and participants for an organizer-side
// iMIP REQUEST or CANCEL message.
type RequestInput struct {
	Organizer   Address
	Attendees   []Address
	UID         string
	Sequence    int
	Summary     string
	Description string
	Location    string
	Start       string
	End         string
	AllDay      bool
	RRule       string
}

// BuildRequest builds an RFC 5546 METHOD:REQUEST invitation/update email.
func BuildRequest(in RequestInput, to Address) (messageID, raw, text string, err error) {
	return buildEventMessage(in, to, "REQUEST")
}

// BuildCancel builds an RFC 5546 METHOD:CANCEL email for an event.
func BuildCancel(in RequestInput, to Address) (messageID, raw, text string, err error) {
	return buildEventMessage(in, to, "CANCEL")
}

func buildEventMessage(in RequestInput, to Address, method string) (messageID, raw, text string, err error) {
	organizerEmail, err := normalizeCalendarEmail(in.Organizer.Email)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid organizer address: %w", err)
	}
	in.Organizer.Email = organizerEmail
	toEmail, err := normalizeCalendarEmail(to.Email)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid recipient address: %w", err)
	}
	to.Email = toEmail
	if strings.TrimSpace(in.UID) == "" {
		return "", "", "", errors.New("missing event UID")
	}
	if len(in.Attendees) == 0 {
		return "", "", "", errors.New("missing attendees")
	}
	attendees := make([]Address, 0, len(in.Attendees))
	for _, att := range in.Attendees {
		email, err := normalizeCalendarEmail(att.Email)
		if err != nil {
			return "", "", "", fmt.Errorf("invalid attendee address %q: %w", att.Email, err)
		}
		att.Email = email
		attendees = append(attendees, att)
	}
	if strings.TrimSpace(in.Start) == "" {
		return "", "", "", errors.New("missing event start")
	}

	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//MailGo//iMIP Invitation//EN")
	cal.Props.SetText(ical.PropMethod, method)
	event := ical.NewEvent()
	event.Props.SetText(ical.PropUID, strings.TrimSpace(in.UID))
	seqProp := ical.NewProp(ical.PropSequence)
	seqProp.Value = strconv.Itoa(in.Sequence)
	event.Props.Set(seqProp)
	event.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())

	organizerProp := ical.NewProp(ical.PropOrganizer)
	if name := sanitizeParam(in.Organizer.Name); name != "" {
		organizerProp.Params.Set(ical.ParamCommonName, name)
	}
	organizerProp.Value = "mailto:" + in.Organizer.Email
	event.Props.Set(organizerProp)

	for _, att := range attendees {
		prop := ical.NewProp(ical.PropAttendee)
		if name := sanitizeParam(att.Name); name != "" {
			prop.Params.Set(ical.ParamCommonName, name)
		}
		prop.Params.Set(ical.ParamRole, "REQ-PARTICIPANT")
		if method == "REQUEST" {
			prop.Params.Set(ical.ParamParticipationStatus, "NEEDS-ACTION")
			prop.Params.Set("RSVP", "TRUE")
		}
		prop.Value = "mailto:" + att.Email
		event.Props.Add(prop)
	}

	summary := sanitizeHeader(in.Summary)
	if summary == "" {
		summary = "Calendar invitation"
	}
	event.Props.SetText(ical.PropSummary, summary)
	description := sanitizeText(in.Description)
	if description != "" {
		event.Props.SetText(ical.PropDescription, description)
	}
	location := sanitizeHeader(in.Location)
	if location != "" {
		event.Props.SetText(ical.PropLocation, location)
	}
	if strings.TrimSpace(in.RRule) != "" {
		prop := ical.NewProp(ical.PropRecurrenceRule)
		prop.Value = strings.TrimSpace(in.RRule)
		event.Props.Set(prop)
	}
	if err := setInviteDateProp(event.Props, ical.PropDateTimeStart, in.Start, in.AllDay); err != nil {
		return "", "", "", fmt.Errorf("invalid event start: %w", err)
	}
	end := strings.TrimSpace(in.End)
	if end == "" {
		if in.AllDay {
			if start, err := time.Parse("2006-01-02", strings.TrimSpace(in.Start)); err == nil {
				end = start.AddDate(0, 0, 1).Format("2006-01-02")
			}
		} else {
			end = strings.TrimSpace(in.Start)
		}
	}
	if err := setInviteDateProp(event.Props, ical.PropDateTimeEnd, end, in.AllDay); err != nil {
		return "", "", "", fmt.Errorf("invalid event end: %w", err)
	}
	if method == "CANCEL" {
		event.Props.SetText(ical.PropStatus, "CANCELLED")
	} else {
		event.Props.SetText(ical.PropStatus, "CONFIRMED")
	}

	cal.Children = append(cal.Children, event.Component)
	var calendarBuf bytes.Buffer
	if err := ical.NewEncoder(&calendarBuf).Encode(cal); err != nil {
		return "", "", "", fmt.Errorf("encode invitation calendar: %w", err)
	}

	if method == "CANCEL" {
		text = "Cancelled: " + summary
	} else {
		var b strings.Builder
		b.WriteString("Invitation: " + summary + "\n")
		b.WriteString("When: " + strings.TrimSpace(in.Start))
		if end != "" && end != strings.TrimSpace(in.Start) {
			b.WriteString(" - " + end)
		}
		b.WriteString("\n")
		if loc := sanitizeHeader(in.Location); loc != "" {
			b.WriteString("Location: " + loc + "\n")
		}
		if description != "" {
			b.WriteString("\n" + description + "\n")
		}
		text = b.String()
	}

	subject := "Invitation: " + summary
	if method == "CANCEL" {
		subject = "Cancelled: " + summary
	}
	now := time.Now()
	messageID = fmt.Sprintf("<%s@%s>", uuid.NewString(), senderDomain(in.Organizer.Email))
	boundary := "----=_Invite_" + uuid.NewString()
	var b strings.Builder
	b.WriteString("From: " + formatAddress(in.Organizer) + "\r\n")
	b.WriteString("To: " + formatAddress(Address{Name: to.Name, Email: to.Email}) + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", sanitizeHeader(subject)) + "\r\n")
	b.WriteString("Date: " + now.Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + messageID + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n")
	b.WriteString("\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	b.WriteString(wrapBase64([]byte(text)))
	b.WriteString("\r\n--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/calendar; charset=utf-8; method=" + method + "\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	b.WriteString(wrapBase64(calendarBuf.Bytes()))
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return messageID, b.String(), text, nil
}

func setInviteDateProp(props ical.Props, name, raw string, allDay bool) error {
	prop := ical.NewProp(name)
	raw = strings.TrimSpace(raw)
	if allDay {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return err
		}
		prop.SetDate(t)
	} else {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return err
		}
		prop.SetDateTime(t.UTC())
	}
	props.Set(prop)
	return nil
}

func normalizeCalendarEmail(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) >= 7 && strings.EqualFold(value[:7], "mailto:") {
		value = value[7:]
	}
	addr, err := mail.ParseAddress(value)
	if err != nil {
		return "", err
	}
	email := strings.TrimSpace(addr.Address)
	if email == "" || !strings.Contains(email, "@") {
		return "", errors.New("invalid email address")
	}
	return email, nil
}

func copyProp(prop ical.Prop) ical.Prop {
	copied := prop
	copied.Params = make(ical.Params, len(prop.Params))
	for name, values := range prop.Params {
		copied.Params[name] = append([]string(nil), values...)
	}
	return copied
}

func sanitizeParam(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return value
}

func sanitizeHeader(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	value = strings.ReplaceAll(value, "\x00", "")
	return strings.TrimSpace(value)
}

func sanitizeText(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	value = strings.ReplaceAll(value, "\x00", "")
	return strings.TrimSpace(value)
}

func formatAddress(addr Address) string {
	parsed := &mail.Address{Name: sanitizeParam(addr.Name), Address: sanitizeHeader(addr.Email)}
	return parsed.String()
}

func senderDomain(address string) string {
	if at := strings.LastIndexByte(address, '@'); at >= 0 && at < len(address)-1 {
		return strings.ToLower(address[at+1:])
	}
	return "mailgo"
}

func wrapBase64(data []byte) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	if len(encoded) <= 76 {
		return encoded
	}
	var b strings.Builder
	for len(encoded) > 76 {
		b.WriteString(encoded[:76])
		b.WriteString("\r\n")
		encoded = encoded[76:]
	}
	b.WriteString(encoded)
	return b.String()
}
