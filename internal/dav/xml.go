package dav

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"strings"

	"mail_go/internal/db"
)

const (
	nsDAV            = "DAV:"
	nsCalDAV         = "urn:ietf:params:xml:ns:caldav"
	nsCardDAV        = "urn:ietf:params:xml:ns:carddav"
	nsCalendarServer = "http://calendarserver.org/ns/"
)

var (
	nameGetCTag               = xml.Name{Space: nsCalendarServer, Local: "getctag"}
	nameCalendarUserAddresses = xml.Name{Space: nsCalDAV, Local: "calendar-user-address-set"}
	nameCalendarData          = xml.Name{Space: nsCalDAV, Local: "calendar-data"}
	nameAddressData           = xml.Name{Space: nsCardDAV, Local: "address-data"}
)

func isCustomProp(name xml.Name) bool {
	return name == nameGetCTag || name == nameCalendarUserAddresses
}

type xmlNode struct {
	Name     xml.Name
	Attr     []xml.Attr
	Children []*xmlNode
	Text     string
}

func xmlElem(space, local string, children ...*xmlNode) *xmlNode {
	return &xmlNode{Name: xml.Name{Space: space, Local: local}, Children: children}
}

func xmlTextElem(space, local, text string) *xmlNode {
	return &xmlNode{Name: xml.Name{Space: space, Local: local}, Text: text}
}

func (n *xmlNode) child(local string) *xmlNode {
	for _, c := range n.Children {
		if c.Name.Local == local {
			return c
		}
	}
	return nil
}

func (n *xmlNode) text() string {
	var sb strings.Builder
	sb.WriteString(n.Text)
	for _, c := range n.Children {
		sb.WriteString(c.text())
	}
	return sb.String()
}

func parseXMLTree(data []byte) (*xmlNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var stack []*xmlNode
	var root *xmlNode
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var attrs []xml.Attr
			for _, a := range t.Attr {
				// xml.Decoder 会把 xmlns 声明同时放入 Attr；去掉它们，
				// 由 xml.Encoder 按 Name.Space 自动生成，避免重复 xmlns。
				if a.Name.Local == "xmlns" || a.Name.Space == "xmlns" {
					continue
				}
				attrs = append(attrs, a)
			}
			node := &xmlNode{Name: t.Name, Attr: attrs}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, node)
			} else if root == nil {
				root = node
			}
			stack = append(stack, node)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("empty XML document")
	}
	return root, nil
}

func encodeXMLTree(root *xmlNode) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	if err := encodeXMLNode(enc, root); err != nil {
		return nil, err
	}
	if err := enc.Flush(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeXMLNode(enc *xml.Encoder, n *xmlNode) error {
	start := xml.StartElement{Name: n.Name, Attr: n.Attr}
	if err := enc.EncodeToken(start); err != nil {
		return err
	}
	if n.Text != "" {
		if err := enc.EncodeToken(xml.CharData(n.Text)); err != nil {
			return err
		}
	}
	for _, child := range n.Children {
		if err := encodeXMLNode(enc, child); err != nil {
			return err
		}
	}
	return enc.EncodeToken(start.End())
}

// requestedPropsFromPropFind 解析 PROPFIND 请求体，返回请求的属性名。
// all 表示 allprop 或空请求体；ok=false 表示请求体无法解析。
func requestedPropsFromPropFind(body []byte) (props map[xml.Name]bool, all bool, ok bool) {
	props = make(map[xml.Name]bool)
	if len(bytes.TrimSpace(body)) == 0 {
		return props, true, true
	}
	root, err := parseXMLTree(body)
	if err != nil || root.Name.Local != "propfind" {
		return nil, false, false
	}
	if root.child("allprop") != nil {
		all = true
	}
	for _, container := range []string{"prop", "include"} {
		if c := root.child(container); c != nil {
			for _, child := range c.Children {
				props[child.Name] = true
			}
		}
	}
	return props, all, true
}

// injectPropFindResponse 在 go-webdav 生成的 PROPFIND 207 响应中补充
// getctag / calendar-user-address-set 等库未实现的属性。
func (s *Server) injectPropFindResponse(kind string, user *db.User, body []byte, respBody []byte) []byte {
	requested, all, ok := requestedPropsFromPropFind(body)
	if !ok {
		return respBody
	}
	knowsGetCTag := all || requested[nameGetCTag]
	knowsAddresses := kind == db.DavKindCalendar && (all || requested[nameCalendarUserAddresses])
	if !knowsGetCTag && !knowsAddresses {
		return respBody
	}

	root, err := parseXMLTree(respBody)
	if err != nil || root.Name.Local != "multistatus" {
		return respBody
	}

	email := userEmail(user)
	for _, resp := range root.Children {
		if resp.Name.Local != "response" {
			continue
		}
		hrefNode := resp.child("href")
		if hrefNode == nil {
			continue
		}
		hrefPath := hrefNode.text()
		if u, err := url.Parse(strings.TrimSpace(hrefPath)); err == nil {
			if u.Path != "" {
				hrefPath = u.Path
			}
		} else {
			hrefPath = strings.TrimSpace(hrefPath)
		}

		var desired []*xmlNode
		if knowsGetCTag {
			if value, found := s.getCTagForHref(kind, user, hrefPath); found {
				desired = append(desired, xmlTextElem(nsCalendarServer, "getctag", value))
			}
		}
		if knowsAddresses && normalizeTrailingSlash(hrefPath) == normalizeTrailingSlash(calPrincipalPath(email)) {
			addressSet := xmlElem(nsCalDAV, "calendar-user-address-set",
				xmlTextElem(nsDAV, "href", "mailto:"+email))
			desired = append(desired, addressSet)
		}
		if len(desired) == 0 {
			continue
		}

		// 移除库返回的 404 自定义属性节点（若请求中带了这些属性），
		// 并删除因此变空的 propstat。
		kept := resp.Children[:0]
		for _, child := range resp.Children {
			if child.Name.Local != "propstat" {
				kept = append(kept, child)
				continue
			}
			prop := child.child("prop")
			if prop == nil {
				kept = append(kept, child)
				continue
			}
			var props []*xmlNode
			for _, p := range prop.Children {
				if isCustomProp(p.Name) {
					continue
				}
				props = append(props, p)
			}
			if len(props) == 0 {
				continue
			}
			prop.Children = props
			kept = append(kept, child)
		}
		resp.Children = kept

		// 合并到已有 200 propstat 中；没有则新建一个。
		merged := false
		for _, child := range kept {
			if child.Name.Local != "propstat" {
				continue
			}
			status := child.child("status")
			prop := child.child("prop")
			if status != nil && strings.Contains(status.text(), "200") && prop != nil {
				prop.Children = append(prop.Children, desired...)
				merged = true
				break
			}
		}
		if !merged {
			propNode := xmlElem(nsDAV, "prop", desired...)
			propstat := xmlElem(nsDAV, "propstat",
				propNode,
				xmlTextElem(nsDAV, "status", "HTTP/1.1 200 OK"),
			)
			resp.Children = append(resp.Children, propstat)
		}
	}

	out, err := encodeXMLTree(root)
	if err != nil {
		return respBody
	}
	return out
}

func normalizeTrailingSlash(p string) string {
	return strings.TrimSuffix(p, "/")
}

func (s *Server) getCTagForHref(kind string, user *db.User, hrefPath string) (string, bool) {
	prefix := calPrefix
	if kind == db.DavKindAddressBook {
		prefix = cardPrefix
	}
	parsed, ok := parseDAVPath(hrefPath, prefix)
	if !ok || parsed.kind != pathCollection || parsed.email != userEmail(user) {
		return "", false
	}
	coll, err := s.storeCollection(user.ID, kind, parsed.collection)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%d", coll.Revision), true
}
