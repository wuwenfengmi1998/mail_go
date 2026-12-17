package dav

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"
)

type cardBackend struct {
	server *Server
}

func cardDAVUIDConflictError() error {
	return carddav.NewPreconditionError(carddav.PreconditionNoUIDConflict)
}

func (b *cardBackend) currentUser(ctx context.Context) (*db.User, error) {
	user, ok := userFromContext(ctx)
	if !ok {
		return nil, webdav.NewHTTPError(http.StatusUnauthorized, errors.New("not authenticated"))
	}
	return user, nil
}

func (b *cardBackend) currentUserPath(ctx context.Context, p string) (*db.User, parsedPath, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return nil, parsedPath{}, err
	}
	parsed, ok := parseDAVPath(p, cardPrefix)
	if !ok || parsed.email != userEmail(user) {
		return nil, parsedPath{}, davNotFound(nil)
	}
	return user, parsed, nil
}

func (b *cardBackend) addressBookForPath(user *db.User, parsed parsedPath) (*db.DavCollection, error) {
	if parsed.kind != pathCollection && parsed.kind != pathObject {
		return nil, davNotFound(nil)
	}
	return b.server.storeCollection(user.ID, db.DavKindAddressBook, parsed.collection)
}

func (b *cardBackend) toAddressBook(user *db.User, coll *db.DavCollection) carddav.AddressBook {
	return carddav.AddressBook{
		Path:            cardCollectionPath(userEmail(user), coll.Name),
		Name:            coll.DisplayName,
		Description:     coll.Description,
		MaxResourceSize: b.server.maxResourceSize,
		SupportedAddressData: []carddav.AddressDataType{
			{ContentType: vcard.MIMEType, Version: "3.0"},
			{ContentType: vcard.MIMEType, Version: "4.0"},
		},
	}
}

func addressObjectFromResource(res *db.DavResource, path string) (*carddav.AddressObject, error) {
	card, err := vcard.NewDecoder(strings.NewReader(res.Data)).Decode()
	if err != nil {
		return nil, err
	}
	return &carddav.AddressObject{
		Path:          path,
		ModTime:       res.UpdatedAt,
		ContentLength: int64(len(res.Data)),
		ETag:          res.ETag,
		Card:          card,
	}, nil
}

func (b *cardBackend) CurrentUserPrincipal(ctx context.Context) (string, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return "", err
	}
	return cardPrincipalPath(userEmail(user)), nil
}

func (b *cardBackend) AddressBookHomeSetPath(ctx context.Context) (string, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return "", err
	}
	return cardHomePath(userEmail(user)), nil
}

func (b *cardBackend) CreateAddressBook(ctx context.Context, ab *carddav.AddressBook) error {
	user, parsed, err := b.currentUserPath(ctx, ab.Path)
	if err != nil {
		return err
	}
	if parsed.kind != pathCollection {
		return webdav.NewHTTPError(http.StatusForbidden, errors.New("address book creation not allowed at given location"))
	}
	displayName := ab.Name
	if displayName == "" {
		displayName = parsed.collection
	}
	coll := &db.DavCollection{
		UserID:      user.ID,
		Kind:        db.DavKindAddressBook,
		Name:        parsed.collection,
		DisplayName: displayName,
		Description: ab.Description,
	}
	if err := b.server.stores.Dav.CreateCollection(coll); err != nil {
		return mapCardDavStoreError(err)
	}
	return nil
}

func (b *cardBackend) ListAddressBooks(ctx context.Context) ([]carddav.AddressBook, error) {
	user, err := b.currentUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := b.server.ensureDefaults(user.ID); err != nil {
		return nil, err
	}
	colls, err := b.server.stores.Dav.ListCollections(user.ID, db.DavKindAddressBook)
	if err != nil {
		return nil, err
	}
	out := make([]carddav.AddressBook, 0, len(colls))
	for i := range colls {
		out = append(out, b.toAddressBook(user, &colls[i]))
	}
	return out, nil
}

func (b *cardBackend) GetAddressBook(ctx context.Context, p string) (*carddav.AddressBook, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	coll, err := b.addressBookForPath(user, parsed)
	if err != nil {
		return nil, mapCardDavStoreError(err)
	}
	ab := b.toAddressBook(user, coll)
	return &ab, nil
}

func (b *cardBackend) DeleteAddressBook(ctx context.Context, p string) error {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return err
	}
	if parsed.kind != pathCollection {
		return davNotFound(nil)
	}
	if parsed.collection == "default" {
		return webdav.NewHTTPError(http.StatusForbidden, errors.New("default address book cannot be deleted"))
	}
	if err := b.server.stores.Dav.DeleteCollection(user.ID, db.DavKindAddressBook, parsed.collection); err != nil {
		return mapCardDavStoreError(err)
	}
	return nil
}

func (b *cardBackend) GetAddressObject(ctx context.Context, p string, req *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathObject {
		return nil, davNotFound(nil)
	}
	coll, err := b.server.storeCollection(user.ID, db.DavKindAddressBook, parsed.collection)
	if err != nil {
		return nil, mapCardDavStoreError(err)
	}
	res, err := b.server.stores.Dav.GetResource(coll.ID, parsed.resource)
	if err != nil {
		return nil, mapCardDavStoreError(err)
	}
	return addressObjectFromResource(res, cardObjectPath(userEmail(user), parsed.collection, parsed.resource))
}

func (b *cardBackend) listAddressObjects(user *db.User, parsed parsedPath) ([]carddav.AddressObject, error) {
	coll, err := b.addressBookForPath(user, parsed)
	if err != nil {
		return nil, err
	}
	resources, err := b.server.stores.Dav.ListResources(coll.ID)
	if err != nil {
		return nil, err
	}
	out := make([]carddav.AddressObject, 0, len(resources))
	for i := range resources {
		ao, err := addressObjectFromResource(&resources[i],
			cardObjectPath(userEmail(user), parsed.collection, resources[i].ResourceName))
		if err != nil {
			return nil, err
		}
		out = append(out, *ao)
	}
	return out, nil
}

func (b *cardBackend) ListAddressObjects(ctx context.Context, p string, req *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathCollection {
		return nil, davNotFound(nil)
	}
	objs, err := b.listAddressObjects(user, parsed)
	if err != nil {
		return nil, mapCardDavStoreError(err)
	}
	return objs, nil
}

func (b *cardBackend) QueryAddressObjects(ctx context.Context, p string, query *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathCollection {
		return nil, davNotFound(nil)
	}
	objs, err := b.listAddressObjects(user, parsed)
	if err != nil {
		return nil, mapCardDavStoreError(err)
	}
	return filterAddressObjects(query, objs)
}

// filterAddressObjects 实现 CardDAV addressbook-query 过滤。
// go-webdav 自带的文本匹配区分大小写且只检查首个字段；这里按
// i;unicode-casemap 的常见预期做大小写不敏感匹配，并支持多值属性。
func filterAddressObjects(query *carddav.AddressBookQuery, objs []carddav.AddressObject) ([]carddav.AddressObject, error) {
	if query == nil {
		return objs, nil
	}
	limit := query.Limit
	if limit <= 0 || limit > len(objs) {
		limit = len(objs)
	}
	out := make([]carddav.AddressObject, 0, limit)
	for _, ao := range objs {
		matched := matchAddressObject(query, &ao)
		if !matched {
			continue
		}
		out = append(out, filterAddressProps(query.DataRequest, ao))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func matchAddressObject(query *carddav.AddressBookQuery, ao *carddav.AddressObject) bool {
	if len(query.PropFilters) == 0 {
		return true
	}
	test := query.FilterTest
	if test == carddav.FilterAllOf {
		for _, pf := range query.PropFilters {
			if !matchAddressPropFilter(pf, ao.Card) {
				return false
			}
		}
		return true
	}
	for _, pf := range query.PropFilters {
		if matchAddressPropFilter(pf, ao.Card) {
			return true
		}
	}
	return false
}

func matchAddressPropFilter(pf carddav.PropFilter, card vcard.Card) bool {
	fields := card[strings.ToUpper(pf.Name)]
	if len(fields) == 0 {
		return pf.IsNotDefined
	}
	if pf.IsNotDefined {
		return false
	}
	if len(pf.TextMatches) == 0 && len(pf.Params) == 0 {
		return true
	}
	// 多值属性：任一字段满足全部条件即可。
	for _, field := range fields {
		if !matchAddressField(pf, field) {
			continue
		}
		return true
	}
	return false
}

func matchAddressField(pf carddav.PropFilter, field *vcard.Field) bool {
	if len(pf.TextMatches) > 0 {
		allOf := pf.Test == carddav.FilterAllOf
		anyMatched := false
		allMatched := true
		for _, tm := range pf.TextMatches {
			ok := matchVCardText(tm, field.Value)
			if ok {
				anyMatched = true
			} else {
				allMatched = false
			}
		}
		if allOf && !allMatched {
			return false
		}
		if !allOf && !anyMatched {
			return false
		}
	}
	for _, paramFilter := range pf.Params {
		value := field.Params.Get(paramFilter.Name)
		if paramFilter.IsNotDefined {
			if value != "" {
				return false
			}
			continue
		}
		if paramFilter.TextMatch != nil && !matchVCardText(*paramFilter.TextMatch, value) {
			return false
		}
	}
	return true
}

func matchVCardText(tm carddav.TextMatch, value string) bool {
	needle := strings.ToLower(tm.Text)
	haystack := strings.ToLower(value)
	var ok bool
	switch tm.MatchType {
	case "", carddav.MatchContains:
		ok = strings.Contains(haystack, needle)
	case carddav.MatchEquals:
		ok = haystack == needle
	case carddav.MatchStartsWith:
		ok = strings.HasPrefix(haystack, needle)
	case carddav.MatchEndsWith:
		ok = strings.HasSuffix(haystack, needle)
	default:
		ok = strings.Contains(haystack, needle)
	}
	if tm.NegateCondition {
		ok = !ok
	}
	return ok
}

func filterAddressProps(req carddav.AddressDataRequest, ao carddav.AddressObject) carddav.AddressObject {
	if req.AllProp || len(req.Props) == 0 {
		return ao
	}
	out := ao
	out.Card = make(vcard.Card)
	if v := ao.Card[vcard.FieldVersion]; len(v) > 0 {
		out.Card[vcard.FieldVersion] = v
	}
	for _, prop := range req.Props {
		key := strings.ToUpper(prop)
		if fields, ok := ao.Card[key]; ok {
			out.Card[key] = fields
		}
	}
	return out
}

func (b *cardBackend) PutAddressObject(ctx context.Context, p string, card vcard.Card, opts *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return nil, err
	}
	if parsed.kind != pathObject {
		return nil, davNotFound(nil)
	}
	uid := card.Value(vcard.FieldUID)
	if uid == "" {
		return nil, carddav.NewPreconditionError(carddav.PreconditionValidAddressData)
	}
	if _, err := b.server.storeCollection(user.ID, db.DavKindAddressBook, parsed.collection); err != nil {
		return nil, mapCardDavStoreError(err)
	}
	if card.Value(vcard.FieldVersion) == "" {
		card.SetValue(vcard.FieldVersion, "3.0")
	}

	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		return nil, webdav.NewHTTPError(http.StatusBadRequest, err)
	}
	data := buf.String()
	if int64(len(data)) > b.server.maxResourceSize {
		return nil, carddav.NewPreconditionError(carddav.PreconditionMaxResourceSize)
	}
	etag := contentETag([]byte(data))
	in := store.DavPutInput{
		UserID:       user.ID,
		Kind:         db.DavKindAddressBook,
		Collection:   parsed.collection,
		ResourceName: parsed.resource,
		UID:          uid,
		ETag:         etag,
		ContentType:  vcard.MIMEType,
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
		return nil, mapCardDavStoreError(err)
	}
	return &carddav.AddressObject{
		Path:          cardObjectPath(userEmail(user), parsed.collection, parsed.resource),
		ModTime:       res.UpdatedAt,
		ContentLength: int64(len(res.Data)),
		ETag:          res.ETag,
		Card:          card,
	}, nil
}

func (b *cardBackend) DeleteAddressObject(ctx context.Context, p string) error {
	user, parsed, err := b.currentUserPath(ctx, p)
	if err != nil {
		return err
	}
	if parsed.kind != pathObject {
		return davNotFound(nil)
	}
	if err := b.server.stores.Dav.DeleteResource(user.ID, db.DavKindAddressBook, parsed.collection, parsed.resource); err != nil {
		return mapCardDavStoreError(err)
	}
	return nil
}
