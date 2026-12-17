package dav

import (
	"context"
	"encoding/xml"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mail_go/config"
	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const (
	testEmail    = "kevin@lmve.net"
	testPassword = "secret-password"
)

func newDAVTestServer(t *testing.T) (*httptest.Server, *store.Stores, *db.User) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "dav.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.User{}, &db.Domain{}, &db.Message{}, &db.BanEntry{}, &db.DavCollection{}, &db.DavResource{}, &db.DavChange{}, &db.DavCollectedState{}, &db.CalendarInviteResponse{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	stores := store.NewStores(gdb)
	domain := &db.Domain{Name: "lmve.net", SmtpPort: 25, ImapPort: 143, Pop3Port: 110}
	if err := stores.Domains.Create(domain); err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	user := &db.User{Username: "kevin", PasswordHash: string(hash), DomainID: domain.ID, IsActive: true}
	if err := stores.Users.Create(user); err != nil {
		t.Fatal(err)
	}
	// 重新读取以带上 Domain 关联
	user, err = stores.Users.GetByEmail(testEmail)
	if err != nil {
		t.Fatal(err)
	}

	davSrv := NewServer(stores, config.BanConfig{MaxFailAttempts: 20, BanDurationMin: 30})
	mux := http.NewServeMux()
	calHandler := davSrv.CalDAVHandler()
	cardHandler := davSrv.CardDAVHandler()
	mux.Handle("/dav/cal", calHandler)
	mux.Handle("/dav/cal/", calHandler)
	mux.Handle("/dav/card", cardHandler)
	mux.Handle("/dav/card/", cardHandler)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The fixture simulates a loopback proxy terminating HTTPS.
		r.Header.Set("X-Forwarded-Proto", "https")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, stores, user
}

type propXML struct {
	GetETag      string `xml:"getetag"`
	GetCTag      string `xml:"getctag"`
	DisplayName  string `xml:"displayname"`
	ResourceType struct {
		Collection  *struct{} `xml:"collection"`
		Calendar    *struct{} `xml:"calendar"`
		AddressBook *struct{} `xml:"addressbook"`
	} `xml:"resourcetype"`
	CalendarUserAddressSet struct {
		Href string `xml:"href"`
	} `xml:"calendar-user-address-set"`
	CalendarHomeSet struct {
		Href string `xml:"href"`
	} `xml:"calendar-home-set"`
	AddressBookHomeSet struct {
		Href string `xml:"href"`
	} `xml:"addressbook-home-set"`
	CurrentUserPrincipal struct {
		Href string `xml:"href"`
	} `xml:"current-user-principal"`
	SupportedComponents struct {
		Comp []struct {
			Name string `xml:"name,attr"`
		} `xml:"comp"`
	} `xml:"supported-calendar-component-set"`
	CalendarData string `xml:"calendar-data"`
	AddressData  string `xml:"address-data"`
}

type propstatXML struct {
	Prop   propXML `xml:"prop"`
	Status string  `xml:"status"`
}

type responseXML struct {
	Href      string        `xml:"href"`
	Propstats []propstatXML `xml:"propstat"`
	Status    string        `xml:"status"`
}

type multistatusXML struct {
	XMLName   xml.Name      `xml:"multistatus"`
	Responses []responseXML `xml:"response"`
	SyncToken string        `xml:"sync-token"`
}

func parseMultiStatus(t *testing.T, body []byte) multistatusXML {
	t.Helper()
	var ms multistatusXML
	if err := xml.Unmarshal(body, &ms); err != nil {
		t.Fatalf("parse multistatus: %v\n%s", err, body)
	}
	return ms
}

func (r responseXML) okProp() propXML {
	var merged propXML
	for _, ps := range r.Propstats {
		if !strings.Contains(ps.Status, "200") {
			continue
		}
		p := ps.Prop
		if merged.GetETag == "" {
			merged.GetETag = p.GetETag
		}
		if merged.GetCTag == "" {
			merged.GetCTag = p.GetCTag
		}
		if merged.DisplayName == "" {
			merged.DisplayName = p.DisplayName
		}
		if merged.CalendarData == "" {
			merged.CalendarData = p.CalendarData
		}
		if merged.AddressData == "" {
			merged.AddressData = p.AddressData
		}
		if merged.CalendarUserAddressSet.Href == "" {
			merged.CalendarUserAddressSet = p.CalendarUserAddressSet
		}
		if merged.CalendarHomeSet.Href == "" {
			merged.CalendarHomeSet = p.CalendarHomeSet
		}
		if merged.AddressBookHomeSet.Href == "" {
			merged.AddressBookHomeSet = p.AddressBookHomeSet
		}
		if merged.CurrentUserPrincipal.Href == "" {
			merged.CurrentUserPrincipal = p.CurrentUserPrincipal
		}
		if len(merged.SupportedComponents.Comp) == 0 {
			merged.SupportedComponents = p.SupportedComponents
		}
		if merged.ResourceType.Collection == nil {
			merged.ResourceType = p.ResourceType
		}
	}
	return merged
}

func (r responseXML) has200GetCTag() bool {
	for _, ps := range r.Propstats {
		if strings.Contains(ps.Status, "200") && ps.Prop.GetCTag != "" {
			return true
		}
	}
	return false
}

func doDAV(t *testing.T, method, url, body, contentType string, headers map[string]string, email, password string) (int, http.Header, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if email != "" {
		req.SetBasicAuth(email, password)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, resp.Header, data
}

func authDAV(t *testing.T, method, url, body, contentType string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	return doDAV(t, method, url, body, contentType, headers, testEmail, testPassword)
}

func TestDAVAuthAndHTTPSEnforcement(t *testing.T) {
	srv, stores, _ := newDAVTestServer(t)

	// 未携带凭证返回 401 与 Basic 质询
	status, hdr, _ := doDAV(t, "PROPFIND", srv.URL+"/dav/cal/", "", "", map[string]string{"Depth": "0"}, "", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", status)
	}
	if !strings.Contains(hdr.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("missing WWW-Authenticate Basic: %q", hdr.Get("WWW-Authenticate"))
	}

	// 错误密码
	status, _, _ = doDAV(t, "PROPFIND", srv.URL+"/dav/cal/", "", "", map[string]string{"Depth": "0"}, testEmail, "wrong")
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", status)
	}

	davSrv := NewServer(stores, config.BanConfig{MaxFailAttempts: 20, BanDurationMin: 30})
	for _, tc := range []struct {
		name, remote, scheme string
		proto                []string
		unix                 bool
		status               int
	}{
		{"public HTTP", "203.0.113.10:4567", "http", nil, false, 403},
		{"public with forged scheme", "203.0.113.10:4567", "http", []string{"https"}, false, 403},
		{"loopback HTTP", "127.0.0.1:4567", "http", nil, false, 403},
		{"loopback proxy", "[::1]:4567", "http", []string{"https"}, false, 207},
		{"proxy HTTP", "127.0.0.1:4567", "http", []string{"http"}, false, 403},
		{"ambiguous schemes", "127.0.0.1:4567", "http", []string{"https, http"}, false, 403},
		{"duplicate scheme headers", "127.0.0.1:4567", "http", []string{"https", "http"}, false, 403},
		{"unix proxy", "@", "http", []string{"https"}, true, 207},
		{"direct TLS", "203.0.113.10:4567", "https", nil, false, 207},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("PROPFIND", tc.scheme+"://mail.lmve.net/dav/cal/", nil)
			req.RemoteAddr = tc.remote
			if tc.unix {
				req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.UnixAddr{Net: "unix"}))
			}
			for _, value := range tc.proto {
				req.Header.Add("X-Forwarded-Proto", value)
			}
			if tc.status == http.StatusMultiStatus {
				req.SetBasicAuth(testEmail, testPassword)
			}
			rr := httptest.NewRecorder()
			davSrv.CalDAVHandler().ServeHTTP(rr, req)
			if rr.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", rr.Code, tc.status, rr.Body.String())
			}
			if tc.status == http.StatusForbidden && rr.Header().Get("WWW-Authenticate") != "" {
				t.Fatal("plaintext DAV request received a Basic challenge")
			}
		})
	}
}

const propfindPrincipal = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:">
  <D:prop><D:current-user-principal/></D:prop>
</D:propfind>`

const propfindCalPrincipal = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:prop>
    <C:calendar-home-set/>
    <C:calendar-user-address-set/>
  </D:prop>
</D:propfind>`

const propfindCalHome = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:CS="http://calendarserver.org/ns/">
  <D:prop>
    <D:resourcetype/>
    <D:displayname/>
    <CS:getctag/>
    <C:supported-calendar-component-set/>
  </D:prop>
</D:propfind>`

const propfindCardPrincipal = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop><C:addressbook-home-set/></D:prop>
</D:propfind>`

const propfindCardHome = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav" xmlns:CS="http://calendarserver.org/ns/">
  <D:prop>
    <D:resourcetype/>
    <D:displayname/>
    <CS:getctag/>
    <C:supported-address-data/>
  </D:prop>
</D:propfind>`

func TestDAVDiscovery(t *testing.T) {
	srv, _, _ := newDAVTestServer(t)

	// OPTIONS 声明 CalDAV 能力
	status, hdr, _ := authDAV(t, "OPTIONS", srv.URL+"/dav/cal/", "", "", nil)
	if status != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", status)
	}
	if !strings.Contains(hdr.Get("DAV"), "calendar-access") {
		t.Fatalf("DAV header = %q, want calendar-access", hdr.Get("DAV"))
	}

	// CalDAV 根路径 -> principal
	status, _, body := authDAV(t, "PROPFIND", srv.URL+"/dav/cal/", propfindPrincipal, "application/xml", map[string]string{"Depth": "0"})
	if status != http.StatusMultiStatus {
		t.Fatalf("root PROPFIND status = %d: %s", status, body)
	}
	ms := parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || ms.Responses[0].okProp().CurrentUserPrincipal.Href != "/dav/cal/kevin@lmve.net/" {
		t.Fatalf("unexpected root response: %s", body)
	}

	// principal -> calendar-home-set + calendar-user-address-set
	status, _, body = authDAV(t, "PROPFIND", srv.URL+"/dav/cal/kevin@lmve.net/", propfindCalPrincipal, "application/xml", map[string]string{"Depth": "0"})
	if status != http.StatusMultiStatus {
		t.Fatalf("principal PROPFIND status = %d: %s", status, body)
	}
	ms = parseMultiStatus(t, body)
	prop := ms.Responses[0].okProp()
	if prop.CalendarHomeSet.Href != "/dav/cal/kevin@lmve.net/calendars/" {
		t.Fatalf("calendar-home-set = %q", prop.CalendarHomeSet.Href)
	}
	if prop.CalendarUserAddressSet.Href != "mailto:kevin@lmve.net" {
		t.Fatalf("calendar-user-address-set = %q", prop.CalendarUserAddressSet.Href)
	}

	// home -> 自动创建默认日历，含 getctag 与 VEVENT/VTODO
	status, _, body = authDAV(t, "PROPFIND", srv.URL+"/dav/cal/kevin@lmve.net/calendars/", propfindCalHome, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("home PROPFIND status = %d: %s", status, body)
	}
	ms = parseMultiStatus(t, body)
	var calResp *responseXML
	for i := range ms.Responses {
		if strings.HasSuffix(ms.Responses[i].Href, "/default/") {
			calResp = &ms.Responses[i]
		}
	}
	if calResp == nil {
		t.Fatalf("default calendar not listed: %s", body)
	}
	prop = calResp.okProp()
	if prop.DisplayName != "Calendar" {
		t.Fatalf("calendar displayname = %q", prop.DisplayName)
	}
	if prop.GetCTag != "0" {
		t.Fatalf("initial getctag = %q, want 0", prop.GetCTag)
	}
	if !calResp.has200GetCTag() {
		t.Fatalf("getctag should be returned in 200 propstat: %s", body)
	}
	comps := map[string]bool{}
	for _, c := range prop.SupportedComponents.Comp {
		comps[c.Name] = true
	}
	if !comps["VEVENT"] || !comps["VTODO"] {
		t.Fatalf("supported components = %+v, want VEVENT+VTODO", prop.SupportedComponents)
	}

	// CardDAV 发现
	status, _, body = authDAV(t, "PROPFIND", srv.URL+"/dav/card/", propfindPrincipal, "application/xml", map[string]string{"Depth": "0"})
	if status != http.StatusMultiStatus || !strings.Contains(string(body), "/dav/card/kevin@lmve.net/") {
		t.Fatalf("card root PROPFIND status=%d body=%s", status, body)
	}
	status, _, body = authDAV(t, "PROPFIND", srv.URL+"/dav/card/kevin@lmve.net/", propfindCardPrincipal, "application/xml", map[string]string{"Depth": "0"})
	if status != http.StatusMultiStatus {
		t.Fatalf("card principal status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if ms.Responses[0].okProp().AddressBookHomeSet.Href != "/dav/card/kevin@lmve.net/addressbooks/" {
		t.Fatalf("addressbook-home-set body=%s", body)
	}
	status, _, body = authDAV(t, "PROPFIND", srv.URL+"/dav/card/kevin@lmve.net/addressbooks/", propfindCardHome, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("card home status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	var cardResp *responseXML
	for i := range ms.Responses {
		if strings.HasSuffix(ms.Responses[i].Href, "/default/") {
			cardResp = &ms.Responses[i]
		}
	}
	if cardResp == nil {
		t.Fatalf("default addressbook not listed: %s", body)
	}
	if cardResp.okProp().DisplayName != "Contacts" || cardResp.okProp().GetCTag != "0" {
		t.Fatalf("unexpected addressbook props: %s", body)
	}
	if !cardResp.has200GetCTag() {
		t.Fatalf("card getctag should be in 200 propstat: %s", body)
	}
}

const event1 = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//MailGo Test//EN\r\nBEGIN:VEVENT\r\nUID:evt-1\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260110T100000Z\r\nDTEND:20260110T110000Z\r\nSUMMARY:Meeting One\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

const event1Updated = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//MailGo Test//EN\r\nBEGIN:VEVENT\r\nUID:evt-1\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260110T100000Z\r\nDTEND:20260110T110000Z\r\nSUMMARY:Meeting One Updated\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

const event2 = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//MailGo Test//EN\r\nBEGIN:VEVENT\r\nUID:evt-2\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260210T100000Z\r\nDTEND:20260210T110000Z\r\nSUMMARY:Meeting Two\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

const task1 = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//MailGo Test//EN\r\nBEGIN:VTODO\r\nUID:task-1\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260115T090000Z\r\nDUE:20260115T100000Z\r\nSUMMARY:Task One\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"

func TestCalDAVCRUDQueriesAndTasks(t *testing.T) {
	srv, _, _ := newDAVTestServer(t)
	base := srv.URL + "/dav/cal/kevin@lmve.net/calendars/default/"
	ct := "text/calendar; charset=utf-8"

	// 创建事件
	status, hdr, body := authDAV(t, http.MethodPut, base+"evt1.ics", event1, ct, nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT event status=%d body=%s", status, body)
	}
	etag1 := hdr.Get("ETag")
	if etag1 == "" {
		t.Fatal("PUT event should return ETag")
	}

	// GET 原始对象
	status, hdr, body = authDAV(t, http.MethodGet, base+"evt1.ics", "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET event status=%d body=%s", status, body)
	}
	mediaType, _, _ := mime.ParseMediaType(hdr.Get("Content-Type"))
	if mediaType != "text/calendar" {
		t.Fatalf("GET content-type=%q", hdr.Get("Content-Type"))
	}
	if !strings.Contains(string(body), "SUMMARY:Meeting One") {
		t.Fatalf("GET body missing summary: %s", body)
	}
	if hdr.Get("ETag") != etag1 {
		t.Fatalf("GET ETag=%q, want %q", hdr.Get("ETag"), etag1)
	}

	// getctag 随写入递增
	status, _, body = authDAV(t, "PROPFIND", base, propfindCalHome, "application/xml", map[string]string{"Depth": "0"})
	if status != http.StatusMultiStatus {
		t.Fatalf("PROPFIND collection status=%d body=%s", status, body)
	}
	ms := parseMultiStatus(t, body)
	if ms.Responses[0].okProp().GetCTag != "1" {
		t.Fatalf("getctag after put = %q, want 1", ms.Responses[0].okProp().GetCTag)
	}

	// 第二个事件
	status, _, body = authDAV(t, http.MethodPut, base+"evt2.ics", event2, ct, nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT event2 status=%d body=%s", status, body)
	}

	// calendar-query 时间范围过滤
	query := `<?xml version="1.0" encoding="utf-8"?>
<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:prop><D:getetag/><C:calendar-data/></D:prop>
  <C:filter>
    <C:comp-filter name="VCALENDAR">
      <C:comp-filter name="VEVENT">
        <C:time-range start="20260101T000000Z" end="20260201T000000Z"/>
      </C:comp-filter>
    </C:comp-filter>
  </C:filter>
</C:calendar-query>`
	status, _, body = authDAV(t, "REPORT", base, query, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("calendar-query status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || !strings.HasSuffix(ms.Responses[0].Href, "/evt1.ics") {
		t.Fatalf("calendar-query responses = %+v, want only evt1", ms.Responses)
	}
	if !strings.Contains(ms.Responses[0].okProp().CalendarData, "Meeting One") {
		t.Fatalf("calendar-data missing content: %+v", ms.Responses[0])
	}
	if ms.Responses[0].okProp().GetETag == "" {
		t.Fatalf("calendar-query missing getetag")
	}

	// calendar-multiget
	multiget := `<?xml version="1.0" encoding="utf-8"?>
<C:calendar-multiget xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:prop><D:getetag/><C:calendar-data/></D:prop>
  <D:href>/dav/cal/kevin@lmve.net/calendars/default/evt1.ics</D:href>
  <D:href>/dav/cal/kevin@lmve.net/calendars/default/evt2.ics</D:href>
</C:calendar-multiget>`
	status, _, body = authDAV(t, "REPORT", base, multiget, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("calendar-multiget status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 2 {
		t.Fatalf("multiget responses=%d, want 2: %s", len(ms.Responses), body)
	}

	// If-Match 条件失败 / 成功
	status, _, _ = authDAV(t, http.MethodPut, base+"evt1.ics", event1Updated, ct, map[string]string{"If-Match": `"bogus"`})
	if status != http.StatusPreconditionFailed {
		t.Fatalf("PUT wrong If-Match status=%d, want 412", status)
	}
	status, _, _ = authDAV(t, http.MethodPut, base+"evt1.ics", event1Updated, ct, map[string]string{"If-Match": etag1})
	if status != http.StatusCreated {
		t.Fatalf("PUT correct If-Match status=%d", status)
	}
	status, _, body = authDAV(t, http.MethodGet, base+"evt1.ics", "", "", nil)
	if status != http.StatusOK || !strings.Contains(string(body), "Meeting One Updated") {
		t.Fatalf("updated GET status=%d body=%s", status, body)
	}

	// UID 冲突
	status, _, body = authDAV(t, http.MethodPut, base+"dup.ics", event1, ct, nil)
	if status != http.StatusConflict || !strings.Contains(string(body), "no-uid-conflict") {
		t.Fatalf("duplicate UID status=%d body=%s", status, body)
	}

	// VTODO 创建 + 查询
	status, _, body = authDAV(t, http.MethodPut, base+"task1.ics", task1, ct, nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT todo status=%d body=%s", status, body)
	}
	todoQuery := strings.Replace(query, "VEVENT", "VTODO", 1)
	status, _, body = authDAV(t, "REPORT", base, todoQuery, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("todo query status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || !strings.HasSuffix(ms.Responses[0].Href, "/task1.ics") {
		t.Fatalf("todo query responses=%+v want task1: %s", ms.Responses, body)
	}
	// 时间范围之外的 VTODO 不返回
	outsideQuery := strings.Replace(todoQuery, `start="20260101T000000Z" end="20260201T000000Z"`, `start="20260301T000000Z" end="20260401T000000Z"`, 1)
	status, _, body = authDAV(t, "REPORT", base, outsideQuery, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("todo outside query status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 0 {
		t.Fatalf("todo outside range should be empty: %s", body)
	}

	// 删除
	status, _, _ = authDAV(t, http.MethodDelete, base+"evt1.ics", "", "", nil)
	if status != http.StatusNoContent {
		t.Fatalf("DELETE status=%d", status)
	}
	status, _, _ = authDAV(t, http.MethodGet, base+"evt1.ics", "", "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("GET deleted status=%d, want 404", status)
	}
}

const contact1 = "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:contact-1\r\nFN:Alice Example\r\nN:Example;Alice;;;\r\nEMAIL;TYPE=work:alice@example.com\r\nEND:VCARD\r\n"
const contact1Updated = "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:contact-1\r\nFN:Alice Updated\r\nN:Example;Alice;;;\r\nEMAIL;TYPE=work:alice@example.com\r\nEND:VCARD\r\n"
const contact2 = "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:contact-2\r\nFN:Bob Example\r\nN:Example;Bob;;;\r\nEMAIL:bob@example.com\r\nEND:VCARD\r\n"

func TestCardDAVCRUDAndQueries(t *testing.T) {
	srv, _, _ := newDAVTestServer(t)
	base := srv.URL + "/dav/card/kevin@lmve.net/addressbooks/default/"
	ct := "text/vcard; charset=utf-8"

	status, hdr, body := authDAV(t, http.MethodPut, base+"alice.vcf", contact1, ct, nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT contact status=%d body=%s", status, body)
	}
	etag1 := hdr.Get("ETag")
	if etag1 == "" {
		t.Fatal("PUT contact missing ETag")
	}

	status, hdr, body = authDAV(t, http.MethodGet, base+"alice.vcf", "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET contact status=%d body=%s", status, body)
	}
	mediaType, _, _ := mime.ParseMediaType(hdr.Get("Content-Type"))
	if mediaType != "text/vcard" {
		t.Fatalf("GET contact content-type=%q", hdr.Get("Content-Type"))
	}
	if !strings.Contains(string(body), "FN:Alice Example") {
		t.Fatalf("GET contact body=%s", body)
	}

	// getctag 递增
	status, _, body = authDAV(t, "PROPFIND", base, propfindCardHome, "application/xml", map[string]string{"Depth": "0"})
	if status != http.StatusMultiStatus {
		t.Fatalf("PROPFIND card collection status=%d body=%s", status, body)
	}
	if ctag := parseMultiStatus(t, body).Responses[0].okProp().GetCTag; ctag != "1" {
		t.Fatalf("card getctag = %q, want 1", ctag)
	}

	// addressbook-query 过滤
	query := `<?xml version="1.0" encoding="utf-8"?>
<C:addressbook-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop><D:getetag/><C:address-data/></D:prop>
  <C:filter>
    <C:prop-filter name="FN">
      <C:text-match collation="i;unicode-casemap" match-type="contains">alice</C:text-match>
    </C:prop-filter>
  </C:filter>
</C:addressbook-query>`
	status, _, body = authDAV(t, "REPORT", base, query, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("addressbook-query status=%d body=%s", status, body)
	}
	ms := parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || !strings.HasSuffix(ms.Responses[0].Href, "/alice.vcf") {
		t.Fatalf("addressbook-query responses=%+v body=%s", ms.Responses, body)
	}
	if !strings.Contains(ms.Responses[0].okProp().AddressData, "Alice Example") {
		t.Fatalf("address-data missing content: %s", body)
	}
	noMatchQuery := strings.Replace(query, ">alice<", ">nobody<", 1)
	status, _, body = authDAV(t, "REPORT", base, noMatchQuery, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("addressbook-query no match status=%d body=%s", status, body)
	}
	if len(parseMultiStatus(t, body).Responses) != 0 {
		t.Fatalf("addressbook-query should have no match: %s", body)
	}

	// 第二个联系人 + multiget
	status, _, body = authDAV(t, http.MethodPut, base+"bob.vcf", contact2, ct, nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT contact2 status=%d body=%s", status, body)
	}
	multiget := `<?xml version="1.0" encoding="utf-8"?>
<C:addressbook-multiget xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop><D:getetag/><C:address-data/></D:prop>
  <D:href>/dav/card/kevin@lmve.net/addressbooks/default/alice.vcf</D:href>
  <D:href>/dav/card/kevin@lmve.net/addressbooks/default/bob.vcf</D:href>
</C:addressbook-multiget>`
	status, _, body = authDAV(t, "REPORT", base, multiget, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("addressbook-multiget status=%d body=%s", status, body)
	}
	if len(parseMultiStatus(t, body).Responses) != 2 {
		t.Fatalf("addressbook-multiget should return 2: %s", body)
	}

	// 条件更新与 UID 冲突
	status, _, _ = authDAV(t, http.MethodPut, base+"alice.vcf", contact1Updated, ct, map[string]string{"If-Match": `"bogus"`})
	if status != http.StatusPreconditionFailed {
		t.Fatalf("contact wrong If-Match status=%d", status)
	}
	status, _, _ = authDAV(t, http.MethodPut, base+"alice.vcf", contact1Updated, ct, map[string]string{"If-Match": etag1})
	if status != http.StatusCreated {
		t.Fatalf("contact correct If-Match status=%d", status)
	}
	status, _, body = authDAV(t, http.MethodPut, base+"dup.vcf", contact1, ct, nil)
	if status != http.StatusConflict || !strings.Contains(string(body), "no-uid-conflict") {
		t.Fatalf("contact duplicate UID status=%d body=%s", status, body)
	}

	// 删除
	status, _, _ = authDAV(t, http.MethodDelete, base+"alice.vcf", "", "", nil)
	if status != http.StatusNoContent {
		t.Fatalf("DELETE contact status=%d", status)
	}
	status, _, _ = authDAV(t, http.MethodGet, base+"alice.vcf", "", "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("GET deleted contact status=%d", status)
	}
}

func TestSyncCollection(t *testing.T) {
	srv, _, _ := newDAVTestServer(t)
	base := srv.URL + "/dav/cal/kevin@lmve.net/calendars/default/"
	ct := "text/calendar; charset=utf-8"

	syncReq := func(token string) string {
		return `<?xml version="1.0" encoding="utf-8"?>
<D:sync-collection xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:sync-token>` + token + `</D:sync-token>
  <D:sync-level>1</D:sync-level>
  <D:prop><D:getetag/><C:calendar-data/></D:prop>
</D:sync-collection>`
	}

	status, _, body := authDAV(t, http.MethodPut, base+"evt1.ics", event1, ct, nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT e1 status=%d body=%s", status, body)
	}

	// 首次同步：空 token 返回全部资源
	status, _, body = authDAV(t, "REPORT", base, syncReq(""), "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("initial sync status=%d body=%s", status, body)
	}
	ms := parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || !strings.HasSuffix(ms.Responses[0].Href, "/evt1.ics") {
		t.Fatalf("initial sync responses=%+v body=%s", ms.Responses, body)
	}
	if !strings.Contains(ms.Responses[0].okProp().CalendarData, "Meeting One") {
		t.Fatalf("sync calendar-data missing: %s", body)
	}
	token1 := ms.SyncToken
	if token1 == "" {
		t.Fatalf("initial sync missing sync-token: %s", body)
	}

	// 无变化时返回空列表和新 token
	status, _, body = authDAV(t, "REPORT", base, syncReq(token1), "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("no-op sync status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 0 {
		t.Fatalf("no-op sync should be empty: %s", body)
	}
	if ms.SyncToken == "" {
		t.Fatal("no-op sync missing token")
	}

	// 新增第二个事件后增量同步只返回 evt2
	status, _, body = authDAV(t, http.MethodPut, base+"evt2.ics", event2, ct, nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT e2 status=%d body=%s", status, body)
	}
	status, _, body = authDAV(t, "REPORT", base, syncReq(token1), "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("incremental sync status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || !strings.HasSuffix(ms.Responses[0].Href, "/evt2.ics") {
		t.Fatalf("incremental sync responses=%+v body=%s", ms.Responses, body)
	}
	token2 := ms.SyncToken

	// 删除 evt1 后返回 404 状态项
	status, _, body = authDAV(t, http.MethodDelete, base+"evt1.ics", "", "", nil)
	if status != http.StatusNoContent {
		t.Fatalf("DELETE e1 status=%d body=%s", status, body)
	}
	status, _, body = authDAV(t, "REPORT", base, syncReq(token2), "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("delete sync status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || !strings.HasSuffix(ms.Responses[0].Href, "/evt1.ics") || !strings.Contains(ms.Responses[0].Status, "404") {
		t.Fatalf("delete sync responses=%+v body=%s", ms.Responses, body)
	}

	// 无效 token
	status, _, body = authDAV(t, "REPORT", base, syncReq("bogus-token"), "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusForbidden || !strings.Contains(string(body), "valid-sync-token") {
		t.Fatalf("invalid token status=%d body=%s", status, body)
	}

	// CardDAV 增量同步基础流程
	cardBase := srv.URL + "/dav/card/kevin@lmve.net/addressbooks/default/"
	status, _, body = authDAV(t, http.MethodPut, cardBase+"alice.vcf", contact1, "text/vcard; charset=utf-8", nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT contact status=%d body=%s", status, body)
	}
	cardSync := `<?xml version="1.0" encoding="utf-8"?>
<D:sync-collection xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:sync-token/>
  <D:sync-level>1</D:sync-level>
  <D:prop><D:getetag/><C:address-data/></D:prop>
</D:sync-collection>`
	status, _, body = authDAV(t, "REPORT", cardBase, cardSync, "application/xml", map[string]string{"Depth": "1"})
	if status != http.StatusMultiStatus {
		t.Fatalf("card sync status=%d body=%s", status, body)
	}
	ms = parseMultiStatus(t, body)
	if len(ms.Responses) != 1 || !strings.HasSuffix(ms.Responses[0].Href, "/alice.vcf") || ms.SyncToken == "" {
		t.Fatalf("card sync response unexpected: %s", body)
	}
}

func TestParseDAVPathRejectsTraversal(t *testing.T) {
	bad := []string{
		"/dav/cal/kevin@lmve.net/../default/",
		"/dav/cal/kevin@lmve.net/calendars/../x.ics",
		"/dav/cal/kevin@lmve.net/calendars/default/..",
		"/dav/cal/kevin@lmve.net/calendars/default/sub/x.ics",
		"/dav/cal/kevin@lmve.net/other/default/",
		"/dav/cal/kevin@lmve.net/calendars/..bad/",
	}
	for _, p := range bad {
		if parsed, ok := parseDAVPath(p, calPrefix); ok {
			t.Errorf("parseDAVPath(%q) = %+v, want rejected", p, parsed)
		}
	}
	good := map[string]pathKind{
		"/dav/cal/kevin@lmve.net/":                          pathPrincipal,
		"/dav/cal/kevin@lmve.net/calendars/":                pathHome,
		"/dav/cal/kevin@lmve.net/calendars/default/":        pathCollection,
		"/dav/cal/kevin@lmve.net/calendars/default/evt.ics": pathObject,
	}
	for p, want := range good {
		parsed, ok := parseDAVPath(p, calPrefix)
		if !ok || parsed.kind != want {
			t.Errorf("parseDAVPath(%q) = %+v ok=%v, want kind %v", p, parsed, ok, want)
		}
	}
}

// TestWebDAVClientInterop 用 go-webdav 自带客户端走一遍发现流程，
// 验证注入属性后的响应能被标准 XML/WebDAV 解析器正常读取。
func TestWebDAVClientInterop(t *testing.T) {
	srv, _, _ := newDAVTestServer(t)
	httpClient := webdav.HTTPClientWithBasicAuth(nil, testEmail, testPassword)
	ctx := context.Background()

	calClient, err := caldav.NewClient(httpClient, srv.URL+"/dav/cal/")
	if err != nil {
		t.Fatal(err)
	}
	principal, err := calClient.FindCurrentUserPrincipal(ctx)
	if err != nil {
		t.Fatalf("FindCurrentUserPrincipal: %v", err)
	}
	if principal != "/dav/cal/kevin@lmve.net/" {
		t.Fatalf("principal = %q", principal)
	}
	home, err := calClient.FindCalendarHomeSet(ctx, principal)
	if err != nil {
		t.Fatalf("FindCalendarHomeSet: %v", err)
	}
	if home != "/dav/cal/kevin@lmve.net/calendars/" {
		t.Fatalf("calendar home = %q", home)
	}
	cals, err := calClient.FindCalendars(ctx, home)
	if err != nil {
		t.Fatalf("FindCalendars: %v", err)
	}
	if len(cals) != 1 || cals[0].Name != "Calendar" || cals[0].Path != "/dav/cal/kevin@lmve.net/calendars/default/" {
		t.Fatalf("calendars = %+v", cals)
	}
	if len(cals[0].SupportedComponentSet) != 2 {
		t.Fatalf("supported components = %+v", cals[0].SupportedComponentSet)
	}

	cardClient, err := carddav.NewClient(httpClient, srv.URL+"/dav/card/")
	if err != nil {
		t.Fatal(err)
	}
	cardPrincipal, err := cardClient.FindCurrentUserPrincipal(ctx)
	if err != nil {
		t.Fatalf("card FindCurrentUserPrincipal: %v", err)
	}
	if cardPrincipal != "/dav/card/kevin@lmve.net/" {
		t.Fatalf("card principal = %q", cardPrincipal)
	}
	bookHome, err := cardClient.FindAddressBookHomeSet(ctx, cardPrincipal)
	if err != nil {
		t.Fatalf("FindAddressBookHomeSet: %v", err)
	}
	books, err := cardClient.FindAddressBooks(ctx, bookHome)
	if err != nil {
		t.Fatalf("FindAddressBooks: %v", err)
	}
	if len(books) != 1 || books[0].Name != "Contacts" || books[0].Path != "/dav/card/kevin@lmve.net/addressbooks/default/" {
		t.Fatalf("address books = %+v", books)
	}
}

func TestDAVUserIsolationAndCredentialCache(t *testing.T) {
	srv, stores, _ := newDAVTestServer(t)

	// 第二个用户
	domain, err := stores.Domains.GetByName("lmve.net")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("bob-secret"), bcrypt.MinCost)
	if err := stores.Users.Create(&db.User{Username: "bob", PasswordHash: string(hash), DomainID: domain.ID, IsActive: true}); err != nil {
		t.Fatal(err)
	}

	base := srv.URL + "/dav/cal/kevin@lmve.net/calendars/default/"
	status, _, body := authDAV(t, http.MethodPut, base+"evt1.ics", event1, "text/calendar; charset=utf-8", nil)
	if status != http.StatusCreated {
		t.Fatalf("PUT status=%d body=%s", status, body)
	}

	// bob 不能读取 kevin 的资源
	status, _, _ = doDAV(t, http.MethodGet, base+"evt1.ics", "", "", nil, "bob@lmve.net", "bob-secret")
	if status != http.StatusNotFound {
		t.Fatalf("cross-user GET status=%d, want 404", status)
	}
	status, _, _ = doDAV(t, http.MethodPut, base+"evt1.ics", event1Updated, "text/calendar; charset=utf-8", nil, "bob@lmve.net", "bob-secret")
	if status != http.StatusNotFound {
		t.Fatalf("cross-user PUT status=%d, want 404", status)
	}

	// 改密后缓存立即失效
	newHash, _ := bcrypt.GenerateFromPassword([]byte("new-secret"), bcrypt.MinCost)
	if err := stores.Users.UpdatePassword(1, string(newHash)); err != nil {
		t.Fatal(err)
	}
	status, _, _ = doDAV(t, http.MethodGet, base+"evt1.ics", "", "", nil, testEmail, testPassword)
	if status != http.StatusUnauthorized {
		t.Fatalf("old password after change status=%d, want 401", status)
	}
	status, _, body = doDAV(t, http.MethodGet, base+"evt1.ics", "", "", nil, testEmail, "new-secret")
	if status != http.StatusOK {
		t.Fatalf("new password status=%d body=%s", status, body)
	}
	if !strings.Contains(string(body), "Meeting One") {
		t.Fatalf("new password body unexpected: %s", body)
	}
}
