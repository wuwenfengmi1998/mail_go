package dav

import (
	"strings"

	"mail_go/internal/db"
)

const (
	calPrefix       = "/dav/cal"
	calHomeSegment  = "calendars"
	cardPrefix      = "/dav/card"
	cardHomeSegment = "addressbooks"
)

type pathKind int

const (
	pathNone pathKind = iota
	pathRoot
	pathPrincipal
	pathHome
	pathCollection
	pathObject
)

type parsedPath struct {
	kind       pathKind
	email      string
	collection string
	resource   string
}

func userEmail(u *db.User) string {
	domain := ""
	if u.Domain.Name != "" {
		domain = u.Domain.Name
	}
	if domain == "" {
		return u.Username
	}
	return u.Username + "@" + domain
}

func principalPath(prefix, email string) string {
	return prefix + "/" + email + "/"
}

func homePath(prefix, segment, email string) string {
	return prefix + "/" + email + "/" + segment + "/"
}

func collectionPath(prefix, segment, email, collection string) string {
	return homePath(prefix, segment, email) + collection + "/"
}

func objectPath(prefix, segment, email, collection, resource string) string {
	return collectionPath(prefix, segment, email, collection) + resource
}

func calPrincipalPath(email string) string { return principalPath(calPrefix, email) }
func calHomePath(email string) string      { return homePath(calPrefix, calHomeSegment, email) }
func calCollectionPath(email, collection string) string {
	return collectionPath(calPrefix, calHomeSegment, email, collection)
}
func calObjectPath(email, collection, resource string) string {
	return objectPath(calPrefix, calHomeSegment, email, collection, resource)
}

func cardPrincipalPath(email string) string { return principalPath(cardPrefix, email) }
func cardHomePath(email string) string {
	return homePath(cardPrefix, cardHomeSegment, email)
}
func cardCollectionPath(email, collection string) string {
	return collectionPath(cardPrefix, cardHomeSegment, email, collection)
}
func cardObjectPath(email, collection, resource string) string {
	return objectPath(cardPrefix, cardHomeSegment, email, collection, resource)
}

// parseDAVPath 解析集合/资源路径，并拒绝空段、"."、".." 等异常路径。
// 返回的 email 为路径中的用户邮箱段，由调用方与当前登录用户比对。
func parseDAVPath(p, prefix string) (parsedPath, bool) {
	if p == prefix || p == prefix+"/" {
		return parsedPath{kind: pathRoot}, true
	}
	if !strings.HasPrefix(p, prefix+"/") {
		return parsedPath{}, false
	}
	rest := strings.TrimPrefix(p, prefix+"/")
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" {
		return parsedPath{kind: pathRoot}, true
	}
	parts := strings.Split(rest, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return parsedPath{}, false
		}
	}
	homeSegment := segmentFromPrefix(prefix)
	switch {
	case len(parts) == 1:
		return parsedPath{kind: pathPrincipal, email: parts[0]}, true

	case len(parts) == 2 && parts[1] == homeSegment:
		return parsedPath{kind: pathHome, email: parts[0]}, true

	case len(parts) == 3 && parts[1] == homeSegment:
		if !validCollectionName(parts[2]) {
			return parsedPath{}, false
		}
		return parsedPath{kind: pathCollection, email: parts[0], collection: parts[2]}, true

	case len(parts) == 4 && parts[1] == homeSegment:
		if !validCollectionName(parts[2]) || !validResourceName(parts[3]) {
			return parsedPath{}, false
		}
		return parsedPath{
			kind:       pathObject,
			email:      parts[0],
			collection: parts[2],
			resource:   parts[3],
		}, true
	}
	return parsedPath{}, false
}

// segmentFromPrefix 返回各协议根路径对应的 home 集合段名。
func segmentFromPrefix(prefix string) string {
	if prefix == cardPrefix {
		return cardHomeSegment
	}
	return calHomeSegment
}

func validCollectionName(name string) bool {
	if name == "" || len(name) > 64 || strings.HasPrefix(name, ".") {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
		default:
			return false
		}
	}
	return true
}

func validResourceName(name string) bool {
	if name == "" || len(name) > 200 || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	return true
}
