package dav

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/store"
	"mail_go/internal/tzutil"

	"github.com/emersion/go-ical"
)

// ImportCalendarInvitation stores a REQUEST invitation's VEVENT in the user's
// default calendar. The original UID is preserved so updates overwrite the
// same event instead of creating duplicates.
func (s *PIMService) ImportCalendarInvitation(userID uint, mailbox, partStat string, raw []byte) error {
	if partStat != "ACCEPTED" && partStat != "TENTATIVE" {
		return fmt.Errorf("invalid participation status %q", partStat)
	}
	cal, err := ical.NewDecoder(strings.NewReader(string(raw))).Decode()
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

	coll, err := s.defaultCollection(userID, db.DavKindCalendar)
	if err != nil {
		return err
	}
	resources, err := s.stores.Dav.ListResources(coll.ID)
	if err != nil {
		return err
	}
	resourceName := ""
	for i := range resources {
		if resources[i].UID == uid {
			resourceName = resources[i].ResourceName
			break
		}
	}
	if resourceName == "" {
		resourceName = invitationResourceName(uid)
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
	})
	return err
}

// RemoveCalendarInvitation deletes any default-calendar event with the given
// UID. It is idempotent and does not create a calendar for a user who has none.
func (s *PIMService) RemoveCalendarInvitation(userID uint, uid string) error {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return nil
	}
	coll, err := s.stores.Dav.GetCollection(userID, db.DavKindCalendar, pimDefaultCollection)
	if err != nil {
		if err == store.ErrDavNotFound {
			return nil
		}
		return err
	}
	resources, err := s.stores.Dav.ListResources(coll.ID)
	if err != nil {
		return err
	}
	names := make([]string, 0, 1)
	for i := range resources {
		if resources[i].UID == uid {
			names = append(names, resources[i].ResourceName)
		}
	}
	if len(names) == 0 {
		return nil
	}
	_, err = s.stores.Dav.DeleteResources(userID, db.DavKindCalendar, pimDefaultCollection, names)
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
	return err == nil && strings.EqualFold(addr.Address, strings.TrimSpace(mailbox))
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
