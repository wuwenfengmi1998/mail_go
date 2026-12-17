package dav

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/imip"
	"mail_go/internal/mailutil"
	"mail_go/internal/store"
	"mail_go/internal/tzutil"

	"github.com/emersion/go-ical"
)

var ErrCalendarInvitationMismatch = errors.New("calendar invitation does not match the stored event")

// CalendarInvitationTarget validates an incoming change against the current
// event in the attendee's default calendar.
func (s *PIMService) CalendarInvitationTarget(userID uint, mailbox string, inv *imip.Invitation) (*db.DavResource, string, error) {
	if inv.Organizer == nil || inv.UID == "" || inv.Attendee == nil || inv.SingleOccurrence || !inv.ValidSequence {
		return nil, "", ErrCalendarInvitationMismatch
	}
	coll, err := s.stores.Dav.GetCollection(userID, db.DavKindCalendar, pimDefaultCollection)
	if err != nil {
		return nil, "", err
	}
	res, err := s.stores.Dav.GetResourceByUID(coll.ID, inv.UID)
	if err != nil {
		return nil, "", err
	}
	cal, err := decodeCalendarResource(res)
	if err != nil {
		return nil, "", err
	}
	event := findComponentByUID(cal, ical.CompEvent, inv.UID)
	if event == nil || !mailutil.SameMailbox(eventOrganizerEmail(event), inv.Organizer.Email) ||
		mailutil.SameMailbox(mailbox, inv.Organizer.Email) || inv.Sequence < eventSequence(event) {
		return nil, "", ErrCalendarInvitationMismatch
	}
	eventUID, _ := event.Props.Text(ical.PropUID)
	if event.Props.Get("RECURRENCE-ID") != nil || strings.TrimSpace(eventUID) != inv.UID {
		return nil, "", ErrCalendarInvitationMismatch
	}
	for _, attendee := range event.Props.Values(ical.PropAttendee) {
		if calendarPropertyMatchesMailbox(&attendee, mailbox) {
			title, _ := event.Props.Text(ical.PropSummary)
			return res, title, nil
		}
	}
	return nil, "", ErrCalendarInvitationMismatch
}

func (s *PIMService) DeleteCalendarInvitation(userID uint, target *db.DavResource) error {
	return s.stores.Dav.DeleteResourceIfUnchanged(userID, db.DavKindCalendar, pimDefaultCollection, target)
}

// ImportCalendarInvitation stores a REQUEST invitation's VEVENT in the user's
// default calendar. The original UID is preserved so updates overwrite the
// same event instead of creating duplicates.
func (s *PIMService) ImportCalendarInvitation(userID uint, mailbox, partStat string, inv *imip.Invitation, verified bool) error {
	if partStat != "ACCEPTED" && partStat != "TENTATIVE" {
		return fmt.Errorf("invalid participation status %q", partStat)
	}
	if !inv.ValidSequence || inv.SingleOccurrence || inv.Organizer == nil || inv.Attendee == nil {
		return ErrCalendarInvitationMismatch
	}
	cal, err := ical.NewDecoder(strings.NewReader(inv.CalendarText)).Decode()
	if err != nil {
		return fmt.Errorf("parse invitation calendar: %w", err)
	}
	event := findMasterComponent(cal, ical.CompEvent)
	if event == nil {
		return fmt.Errorf("invitation has no VEVENT")
	}
	uid, _ := event.Props.Text(ical.PropUID)
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return fmt.Errorf("invitation has no UID")
	}
	// Stored calendar objects are not iTIP messages.
	cal.Props.Del(ical.PropMethod)
	normalizeCalendarTimezones(cal.Component)

	updated := false
	var apply func(comp *ical.Component)
	apply = func(comp *ical.Component) {
		if strings.EqualFold(comp.Name, ical.CompEvent) {
			if comp.Props.Get(ical.PropDateTimeStamp) == nil {
				comp.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
			}
			props := comp.Props[ical.PropAttendee]
			for i := range props {
				if calendarPropertyMatchesMailbox(&props[i], mailbox) {
					props[i].Params.Set(ical.ParamParticipationStatus, partStat)
					updated = true
				}
			}
			comp.Props[ical.PropAttendee] = props
		}
		for _, child := range comp.Children {
			apply(child)
		}
	}
	apply(cal.Component)
	if !updated {
		return fmt.Errorf("invitation has no attendee matching %q", mailbox)
	}

	if _, err := s.defaultCollection(userID, db.DavKindCalendar); err != nil {
		return err
	}
	resourceName := invitationResourceName(uid)
	ifMatch, ifNoneMatch := "", "*"
	existing, _, err := s.CalendarInvitationTarget(userID, mailbox, inv)
	switch {
	case err == nil:
		if !verified {
			return ErrCalendarInvitationMismatch
		}
		resourceName, ifMatch, ifNoneMatch = existing.ResourceName, existing.ETag, ""
	case !errors.Is(err, store.ErrDavNotFound):
		return err
	}
	var buf strings.Builder
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return fmt.Errorf("encode imported event: %w", err)
	}
	data := buf.String()
	if int64(len(data)) > maxDavResourceSize {
		return pimInvalid("事件数据过大")
	}
	_, err = s.stores.Dav.PutResource(store.DavPutInput{
		UserID:       userID,
		Kind:         db.DavKindCalendar,
		Collection:   pimDefaultCollection,
		ResourceName: resourceName,
		UID:          uid,
		ETag:         contentETag([]byte(data)),
		ContentType:  ical.MIMEType,
		Data:         data,
		IfMatch:      ifMatch,
		IfNoneMatch:  ifNoneMatch,
	})
	return err
}

func normalizeCalendarTimezones(comp *ical.Component) {
	if comp == nil {
		return
	}
	for name, props := range comp.Props {
		for i := range props {
			if tzid := props[i].Params.Get(ical.ParamTimezoneID); tzid != "" {
				props[i].Params.Set(ical.ParamTimezoneID, tzutil.IANA(tzid))
			}
			if strings.EqualFold(props[i].Name, "TZID") {
				props[i].Value = tzutil.IANA(props[i].Value)
			}
		}
		comp.Props[name] = props
	}
	for _, child := range comp.Children {
		normalizeCalendarTimezones(child)
	}
}

func calendarPropertyMatchesMailbox(prop *ical.Prop, mailbox string) bool {
	if prop == nil || strings.TrimSpace(mailbox) == "" {
		return false
	}
	value := strings.TrimSpace(prop.Value)
	if len(value) >= 7 && strings.EqualFold(value[:7], "mailto:") {
		value = value[7:]
	}
	if q := strings.IndexByte(value, '?'); q >= 0 {
		value = value[:q]
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && mailutil.SameMailbox(addr.Address, strings.TrimSpace(mailbox))
}

func invitationResourceName(uid string) string {
	if len(uid) > 0 && len(uid) <= 200 {
		safe := true
		for _, r := range uid {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
				r == '@' || r == '-' || r == '_' || r == '.' {
				continue
			}
			safe = false
			break
		}
		if safe {
			return uid + "." + ical.Extension
		}
	}
	sum := sha256.Sum256([]byte(uid))
	return "invite-" + hex.EncodeToString(sum[:]) + "." + ical.Extension
}
