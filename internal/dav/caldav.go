package dav

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

type calBackend struct {
	server *Server
}

func contentETag(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func davNotFound(err error) error {
	if err == nil {
		err = store.ErrDavNotFound
	}
	return webdav.NewHTTPError(http.StatusNotFound, err)
}

func mapDavStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrDavNotFound):
		return webdav.NewHTTPError(http.StatusNotFound, err)
	case errors.Is(err, store.ErrDavPreconditionFailed):
		return webdav.NewHTTPError(http.StatusPreconditionFailed, err)
	case errors.Is(err, store.ErrDavUIDConflict):
		return caldav.NewPreconditionError(caldav.PreconditionNoUIDConflict)
	case errors.Is(err, store.ErrDavConflict):
		return webdav.NewHTTPError(http.StatusConflict, err)
	default:
		return err
	}
}

func mapCardDavStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrDavNotFound):
		return webdav.NewHTTPError(http.StatusNotFound, err)
	case errors.Is(err, store.ErrDavPreconditionFailed):
		return webdav.NewHTTPError(http.StatusPreconditionFailed, err)
	case errors.Is(err, store.ErrDavUIDConflict):
		return cardDAVUIDConflictError()
	case errors.Is(err, store.ErrDavConflict):
		return webdav.NewHTTPError(http.StatusConflict, err)
	default:
		return err
	}
}

func (b *calBackend) currentUser(ctx context.Context) (*db.User, error) {
	user, ok := userFromContext(ctx)
	if !ok {
		return nil, webdav.NewHTTPError(http.StatusUnauthorized, errors.New("not authenticated"))
	}
	return user, nil
}

func (b *calBackend) currentUserPath(ctx context.Context, p string) (*db.User, parsedPath, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return nil, parsedPath{}, err
	}
	parsed, ok := parseDAVPath(p, calPrefix)
	if !ok || parsed.email != userEmail(user) {
		return nil, parsedPath{}, davNotFound(nil)
	}
	return user, parsed, nil
}

func (b *calBackend) calendarForCollection(user *db.User, parsed parsedPath) (*db.DavCollection, error) {
	if parsed.kind != pathCollection && parsed.kind != pathObject {
		return nil, davNotFound(nil)
	}
	return b.server.storeCollection(user.ID, db.DavKindCalendar, parsed.collection)
}

func collectionSupportedComponents(coll *db.DavCollection) []string {
	if coll.SupportedComponents == "" {
		return []string{ical.CompEvent, ical.CompToDo}
	}
	parts := strings.Split(coll.SupportedComponents, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func collectionSupportsComponent(coll *db.DavCollection, name string) bool {
	for _, c := range collectionSupportedComponents(coll) {
		if strings.EqualFold(c, name) {
			return true
		}
	}
	return false
}

func (b *calBackend) toCalendar(user *db.User, coll *db.DavCollection) caldav.Calendar {
	return caldav.Calendar{
		Path:                  calCollectionPath(userEmail(user), coll.Name),
		Name:                  coll.DisplayName,
		Description:           coll.Description,
		Color:                 coll.Color,
		SupportedComponentSet: collectionSupportedComponents(coll),
		MaxResourceSize:       b.server.maxResourceSize,
	}
}

func calendarObjectFromResource(res *db.DavResource, path string) (*caldav.CalendarObject, error) {
	cal, err := ical.NewDecoder(strings.NewReader(res.Data)).Decode()
	if err != nil {
		return nil, err
	}
	return &caldav.CalendarObject{
		Path:          path,
		ModTime:       res.UpdatedAt,
		ContentLength: int64(len(res.Data)),
		ETag:          res.ETag,
		Data:          cal,
	}, nil
}

func (b *calBackend) CurrentUserPrincipal(ctx context.Context) (string, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return "", err
	}
	return calPrincipalPath(userEmail(user)), nil
}

func (b *calBackend) CalendarHomeSetPath(ctx context.Context) (string, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return "", err
	}
	return calHomePath(userEmail(user)), nil
}

func (b *calBackend) CreateCalendar(ctx context.Context, calendar *caldav.Calendar) error {
	user, parsed, err := b.currentUserPath(ctx, calendar.Path)
	if err != nil {
		return err
	}
	if parsed.kind != pathCollection {
		return webdav.NewHTTPError(http.StatusForbidden, errors.New("calendar creation not allowed at given location"))
	}
	displayName := calendar.Name
	if displayName == "" {
		displayName = parsed.collection
	}
	coll := &db.DavCollection{
		UserID:              user.ID,
		Kind:                db.DavKindCalendar,
		Name:                parsed.collection,
		DisplayName:         displayName,
		Description:         calendar.Description,
		Color:               calendar.Color,
		SupportedComponents: "VEVENT,VTODO",
	}
	if err := b.server.stores.Dav.CreateCollection(coll); err != nil {
		return mapDavStoreError(err)
	}
	return nil
}

func (b *calBackend) ListCalendars(ctx context.Context) ([]caldav.Calendar, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := b.server.ensureDefaults(user.ID); err != nil {
		return nil, err
	}
	colls, err := b.server.stores.Dav.ListCollections(user.ID, db.DavKindCalendar)
	if err != nil {
		return nil, err
	}
	out := make([]caldav.Calendar, 0, len(colls))
	for i := range colls {
		out = append(out, b.toCalendar(user, &colls[i]))
	}
	return out, nil
}

func (b *calBackend) GetCalendar(ctx context.Context, p string) (*caldav.Calendar, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	coll, err := b.calendarForCollection(user, parsed)
	if err != nil {
		return nil, mapDavStoreError(err)
	}
	cal := b.toCalendar(user, coll)
	return &cal, nil
}

func (b *calBackend) GetCalendarObject(ctx context.Context, p string, req *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathObject {
		return nil, davNotFound(nil)
	}
	coll, err := b.server.storeCollection(user.ID, db.DavKindCalendar, parsed.collection)
	if err != nil {
		return nil, mapDavStoreError(err)
	}
	res, err := b.server.stores.Dav.GetResource(coll.ID, parsed.resource)
	if err != nil {
		return nil, mapDavStoreError(err)
	}
	co, err := calendarObjectFromResource(res, calObjectPath(userEmail(user), parsed.collection, parsed.resource))
	if err != nil {
		return nil, err
	}
	return co, nil
}

func (b *calBackend) listCalendarObjects(user *db.User, parsed parsedPath) ([]caldav.CalendarObject, error) {
	coll, err := b.calendarForCollection(user, parsed)
	if err != nil {
		return nil, err
	}
	resources, err := b.server.stores.Dav.ListResources(coll.ID)
	if err != nil {
		return nil, err
	}
	out := make([]caldav.CalendarObject, 0, len(resources))
	for i := range resources {
		co, err := calendarObjectFromResource(&resources[i],
			calObjectPath(userEmail(user), parsed.collection, resources[i].ResourceName))
		if err != nil {
			return nil, err
		}
		out = append(out, *co)
	}
	return out, nil
}

func (b *calBackend) ListCalendarObjects(ctx context.Context, p string, req *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathCollection {
		return nil, davNotFound(nil)
	}
	objs, err := b.listCalendarObjects(user, parsed)
	if err != nil {
		return nil, mapDavStoreError(err)
	}
	return objs, nil
}

func (b *calBackend) QueryCalendarObjects(ctx context.Context, p string, query *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathCollection {
		return nil, davNotFound(nil)
	}
	objs, err := b.listCalendarObjects(user, parsed)
	if err != nil {
		return nil, mapDavStoreError(err)
	}
	return filterCalendarObjects(query, objs)
}

func (b *calBackend) PutCalendarObject(ctx context.Context, p string, calendar *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathObject {
		return nil, davNotFound(nil)
	}
	eventType, uid, err := caldav.ValidateCalendarObject(calendar)
	if err != nil || uid == "" {
		return nil, caldav.NewPreconditionError(caldav.PreconditionValidCalendarObjectResource)
	}
	coll, err := b.server.storeCollection(user.ID, db.DavKindCalendar, parsed.collection)
	if err != nil {
		return nil, mapDavStoreError(err)
	}
	if !collectionSupportsComponent(coll, eventType) {
		return nil, caldav.NewPreconditionError(caldav.PreconditionSupportedCalendarComponent)
	}

	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(calendar); err != nil {
		return nil, webdav.NewHTTPError(http.StatusBadRequest, err)
	}
	data := buf.String()
	if int64(len(data)) > b.server.maxResourceSize {
		return nil, caldav.NewPreconditionError(caldav.PreconditionMaxResourceSize)
	}
	etag := contentETag([]byte(data))
	in := store.DavPutInput{
		UserID:       user.ID,
		Kind:         db.DavKindCalendar,
		Collection:   parsed.collection,
		ResourceName: parsed.resource,
		UID:          uid,
		ETag:         etag,
		ContentType:  ical.MIMEType,
		Data:         data,
	}
	if opts != nil {
		if opts.IfMatch.IsSet() {
			in.IfMatch = string(opts.IfMatch)
		}
		if opts.IfNoneMatch.IsSet() {
			in.IfNoneMatch = string(opts.IfNoneMatch)
		}
	}
	res, err := b.server.stores.Dav.PutResource(in)
	if err != nil {
		return nil, mapDavStoreError(err)
	}
	return &caldav.CalendarObject{
		Path:          calObjectPath(userEmail(user), parsed.collection, parsed.resource),
		ModTime:       res.UpdatedAt,
		ContentLength: int64(len(res.Data)),
		ETag:          res.ETag,
		Data:          calendar,
	}, nil
}

func (b *calBackend) DeleteCalendarObject(ctx context.Context, p string) error {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return err
	}
	switch parsed.kind {
	case pathObject:
		if err := b.server.stores.Dav.DeleteResource(user.ID, db.DavKindCalendar, parsed.collection, parsed.resource); err != nil {
			return mapDavStoreError(err)
		}
		return nil
	case pathCollection:
		if parsed.collection == "default" {
			return webdav.NewHTTPError(http.StatusForbidden, errors.New("default calendar cannot be deleted"))
		}
		if err := b.server.stores.Dav.DeleteCollection(user.ID, db.DavKindCalendar, parsed.collection); err != nil {
			return mapDavStoreError(err)
		}
		return nil
	default:
		return davNotFound(nil)
	}
}

// ---- calendar-query 过滤（补齐 go-webdav 对 VTODO 时间范围的支持） ----

func filterCalendarObjects(query *caldav.CalendarQuery, objs []caldav.CalendarObject) ([]caldav.CalendarObject, error) {
	if query == nil {
		return objs, nil
	}
	root := query.CompFilter
	if strings.ToUpper(root.Name) != ical.CompCalendar || len(root.Comps) == 0 {
		return caldav.Filter(query, objs)
	}

	out := make([]caldav.CalendarObject, 0, len(objs))
	for _, co := range objs {
		matched := false
		for _, child := range root.Comps {
			if strings.EqualFold(child.Name, ical.CompToDo) {
				ok := matchTodoFilter(child, co.Data)
				if ok {
					matched = true
					break
				}
				continue
			}
			copyRoot := root
			copyRoot.Comps = []caldav.CompFilter{child}
			copyQuery := *query
			copyQuery.CompFilter = copyRoot
			ok, err := caldav.Match(copyRoot, &co)
			if err != nil {
				return nil, err
			}
			if ok {
				matched = true
				break
			}
		}
		if matched {
			out = append(out, co)
		}
	}
	return out, nil
}

func matchTodoFilter(filter caldav.CompFilter, cal *ical.Calendar) bool {
	var comps []*ical.Component
	if cal != nil && cal.Component != nil {
		for _, child := range cal.Children {
			if strings.EqualFold(child.Name, filter.Name) {
				comps = append(comps, child)
			}
		}
	}
	if filter.IsNotDefined {
		return len(comps) == 0
	}
	if len(comps) == 0 {
		return false
	}
	for _, comp := range comps {
		if !filter.Start.IsZero() && !matchTodoTimeRange(filter.Start, filter.End, comp) {
			continue
		}
		if !matchTodoProps(filter.Props, comp) {
			continue
		}
		return true
	}
	return false
}

func matchTodoTimeRange(start, end time.Time, comp *ical.Component) bool {
	// 有重复规则时，按 DTSTART 展开判断；失败则保守地视为匹配。
	if comp.Props.Get(ical.PropRecurrenceRule) != nil && comp.Props.Get(ical.PropDateTimeStart) != nil {
		if rset, err := comp.RecurrenceSet(start.Location()); err == nil && rset != nil {
			return len(rset.Between(start, end, true)) > 0
		}
		return true
	}

	var dtStart, due, completed time.Time
	if prop := comp.Props.Get(ical.PropDateTimeStart); prop != nil {
		if t, err := prop.DateTime(start.Location()); err == nil {
			dtStart = t
		}
	}
	if prop := comp.Props.Get(ical.PropDue); prop != nil {
		if t, err := prop.DateTime(start.Location()); err == nil {
			due = t
		}
	}
	if prop := comp.Props.Get(ical.PropCompleted); prop != nil {
		if t, err := prop.DateTime(start.Location()); err == nil {
			completed = t
		}
	}
	if dtStart.IsZero() && due.IsZero() && completed.IsZero() {
		// 没有日期的待办在所有时间范围查询中都返回，避免任务列表漏项。
		return true
	}

	begin := dtStart
	if begin.IsZero() {
		begin = due
	}
	if begin.IsZero() {
		begin = completed
	}
	finish := due
	if finish.IsZero() {
		if durProp := comp.Props.Get(ical.PropDuration); durProp != nil && !dtStart.IsZero() {
			if dur, err := durProp.Duration(); err == nil {
				finish = dtStart.Add(dur)
			}
		}
	}
	if finish.IsZero() {
		finish = begin
	}

	if end.IsZero() {
		return !finish.Before(start)
	}
	if begin.IsZero() {
		return !finish.Before(start) && !finish.After(end)
	}
	return begin.Before(end) && !finish.Before(start)
}

func matchTodoProps(filters []caldav.PropFilter, comp *ical.Component) bool {
	for _, pf := range filters {
		props := comp.Props[strings.ToUpper(pf.Name)]
		if len(props) == 0 {
			if pf.IsNotDefined {
				continue
			}
			return false
		}
		if pf.IsNotDefined {
			return false
		}
		if !matchTodoProp(pf, props) {
			return false
		}
	}
	return true
}

// matchTodoProp 判断同名属性中是否至少有一个满足过滤条件。
func matchTodoProp(pf caldav.PropFilter, props []ical.Prop) bool {
	for _, prop := range props {
		ok := true
		if pf.TextMatch != nil {
			text := prop.Value
			if t, err := prop.Text(); err == nil {
				text = t
			}
			matched := strings.Contains(strings.ToLower(text), strings.ToLower(pf.TextMatch.Text))
			if pf.TextMatch.NegateCondition {
				matched = !matched
			}
			ok = matched
		}
		if ok && !pf.Start.IsZero() {
			t, err := prop.DateTime(pf.Start.Location())
			if err != nil || t.Before(pf.Start) || (!pf.End.IsZero() && t.After(pf.End)) {
				ok = false
			}
		}
		if ok {
			for _, param := range pf.ParamFilter {
				value := prop.Params.Get(param.Name)
				if param.IsNotDefined {
					if value != "" {
						ok = false
						break
					}
					continue
				}
				if param.TextMatch != nil {
					matched := strings.Contains(strings.ToLower(value), strings.ToLower(param.TextMatch.Text))
					if param.TextMatch.NegateCondition {
						matched = !matched
					}
					if !matched {
						ok = false
						break
					}
				}
			}
		}
		if ok {
			return true
		}
	}
	return false
}
