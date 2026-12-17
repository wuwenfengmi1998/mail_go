package dav

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"mail_go/internal/db"
)

const syncTokenPrefix = "urn:mailgo:dav:sync"

func makeSyncToken(collectionID, revision uint) string {
	return fmt.Sprintf("%s:%d:%d", syncTokenPrefix, collectionID, revision)
}

func parseSyncToken(token string, collectionID uint) (uint, bool) {
	if token == "" {
		return 0, true
	}
	parts := strings.Split(token, ":")
	if len(parts) != 6 || strings.Join(parts[:4], ":") != syncTokenPrefix {
		return 0, false
	}
	id, err := strconv.ParseUint(parts[4], 10, 64)
	if err != nil || uint(id) != collectionID {
		return 0, false
	}
	rev, err := strconv.ParseUint(parts[5], 10, 64)
	if err != nil {
		return 0, false
	}
	return uint(rev), true
}

func writeXML(w http.ResponseWriter, status int, root *xmlNode) {
	body, err := encodeXMLTree(root)
	if err != nil {
		http.Error(w, "failed to encode XML response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeValidSyncTokenError(w http.ResponseWriter) {
	root := xmlElem(nsDAV, "error", xmlElem(nsDAV, "valid-sync-token"))
	writeXML(w, http.StatusForbidden, root)
}

func (s *Server) handleSyncCollection(w http.ResponseWriter, r *http.Request, kind string, user *db.User, root *xmlNode) {
	prefix := calPrefix
	objectPathFn := calObjectPath
	if kind == db.DavKindAddressBook {
		prefix = cardPrefix
		objectPathFn = cardObjectPath
	}
	parsed, ok := parseDAVPath(r.URL.Path, prefix)
	if !ok || parsed.kind != pathCollection || parsed.email != userEmail(user) {
		http.NotFound(w, r)
		return
	}
	coll, err := s.storeCollection(user.ID, kind, parsed.collection)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	var requestedToken string
	if tokenNode := root.child("sync-token"); tokenNode != nil {
		requestedToken = strings.TrimSpace(tokenNode.text())
	}
	since, valid := parseSyncToken(requestedToken, coll.ID)
	if !valid || since > coll.Revision {
		writeValidSyncTokenError(w)
		return
	}

	// 收集请求属性
	var requested []string
	if propNode := root.child("prop"); propNode != nil {
		for _, child := range propNode.Children {
			name := child.Name.Local
			switch name {
			case "getetag", "getcontenttype", "getcontentlength", "getlastmodified",
				"calendar-data", "address-data":
				requested = append(requested, name)
			}
		}
	}
	if len(requested) == 0 {
		requested = []string{"getetag"}
	}

	newRevision := coll.Revision
	var responses []*xmlNode

	if requestedToken == "" {
		resources, err := s.stores.Dav.ListResources(coll.ID)
		if err != nil {
			http.Error(w, "failed to list resources", http.StatusInternalServerError)
			return
		}
		for i := range resources {
			href := objectPathFn(userEmail(user), parsed.collection, resources[i].ResourceName)
			responses = append(responses, syncUpdatedResponse(href, &resources[i], kind, requested))
		}
	} else if since < coll.Revision {
		changes, err := s.stores.Dav.ListChangesSince(coll.ID, since)
		if err != nil {
			http.Error(w, "failed to list changes", http.StatusInternalServerError)
			return
		}
		latest := make(map[string]db.DavChange, len(changes))
		for _, ch := range changes {
			latest[ch.ResourceName] = ch
		}
		names := make([]string, 0, len(latest))
		for name := range latest {
			names = append(names, name)
		}
		sort.Slice(names, func(i, j int) bool {
			return latest[names[i]].Revision < latest[names[j]].Revision
		})

		resources, err := s.stores.Dav.ListResources(coll.ID)
		if err != nil {
			http.Error(w, "failed to list resources", http.StatusInternalServerError)
			return
		}
		byName := make(map[string]*db.DavResource, len(resources))
		for i := range resources {
			byName[resources[i].ResourceName] = &resources[i]
		}
		for _, name := range names {
			href := objectPathFn(userEmail(user), parsed.collection, name)
			if ch := latest[name]; ch.Deleted || byName[name] == nil {
				responses = append(responses, xmlElem(nsDAV, "response",
					xmlTextElem(nsDAV, "href", href),
					xmlTextElem(nsDAV, "status", "HTTP/1.1 404 Not Found"),
				))
				continue
			}
			responses = append(responses, syncUpdatedResponse(href, byName[name], kind, requested))
		}
	}

	ms := xmlElem(nsDAV, "multistatus", responses...)
	ms.Children = append(ms.Children, xmlTextElem(nsDAV, "sync-token", makeSyncToken(coll.ID, newRevision)))
	writeXML(w, http.StatusMultiStatus, ms)
}

func syncUpdatedResponse(href string, res *db.DavResource, kind string, requested []string) *xmlNode {
	var props []*xmlNode
	for _, name := range requested {
		switch name {
		case "getetag":
			props = append(props, xmlTextElem(nsDAV, "getetag", `"`+res.ETag+`"`))
		case "getcontenttype":
			contentType := res.ContentType
			if contentType == "" {
				if kind == db.DavKindAddressBook {
					contentType = "text/vcard"
				} else {
					contentType = "text/calendar"
				}
			}
			props = append(props, xmlTextElem(nsDAV, "getcontenttype", contentType))
		case "getcontentlength":
			props = append(props, xmlTextElem(nsDAV, "getcontentlength", strconv.FormatInt(int64(len(res.Data)), 10)))
		case "getlastmodified":
			props = append(props, xmlTextElem(nsDAV, "getlastmodified", res.UpdatedAt.UTC().Format(http.TimeFormat)))
		case "calendar-data":
			if kind == db.DavKindCalendar {
				props = append(props, xmlTextElem(nsCalDAV, "calendar-data", res.Data))
			}
		case "address-data":
			if kind == db.DavKindAddressBook {
				props = append(props, xmlTextElem(nsCardDAV, "address-data", res.Data))
			}
		}
	}
	if len(props) == 0 {
		props = append(props, xmlTextElem(nsDAV, "getetag", `"`+res.ETag+`"`))
	}
	propstat := xmlElem(nsDAV, "propstat",
		xmlElem(nsDAV, "prop", props...),
		xmlTextElem(nsDAV, "status", "HTTP/1.1 200 OK"),
	)
	return xmlElem(nsDAV, "response",
		xmlTextElem(nsDAV, "href", href),
		propstat,
	)
}
