package sas

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// PROC HTTP request source (URL, HEADERS, body) never reaches the rendered
// HTML, even when the step is denied, while the denial and other steps show.
func TestHTTPSourceNotEchoed(t *testing.T) {
	s := httpSession(t, false)
	s.RunProgram(`%let tok = hunter2secret;
proc http url="http://example.invalid/x?token=&tok" method="post" in="body-secret-data";
  headers "Authorization"="Bearer &tok";
run;
%put visible_marker;
data marker_step; x = 1; run;`)
	html := s.RenderHTML("sago")
	for _, secret := range []string{"hunter2secret", "token=", "Authorization", "Bearer", "body-secret-data", "example.invalid"} {
		if strings.Contains(html, secret) {
			t.Errorf("rendered HTML leaks %q", secret)
		}
	}
	for _, shown := range []string{"allow-http", "data marker_step"} {
		if !strings.Contains(html, shown) {
			t.Errorf("rendered HTML missing %q", shown)
		}
	}
}

// runHTTPWith runs a single PROC HTTP step through runHTTP with the given
// client, so a test can use a short deadline without a global registration.
func runHTTPWith(s *Session, client *http.Client, src string) error {
	stmts := SplitProgram(src, s.Macros, s.Log)
	header := stmts[0]
	p := &ProcStep{Name: "HTTP", Header: header, Opts: ParseOpts(header.Toks[2:]), Body: stmts[1:], Line: header.Line}
	return runHTTP(s, p, client)
}

func httpSession(t *testing.T, allow bool) *Session {
	t.Helper()
	s := NewSession(t.TempDir())
	s.AllowHTTP = allow
	return s
}

func logText(s *Session) string {
	var b strings.Builder
	for _, e := range s.Log.Entries {
		b.WriteString(e.String() + "\n")
	}
	return b.String()
}

func TestProcHTTPDeniedByDefault(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	s := httpSession(t, false)
	s.Macros["SYS_PROCHTTP_STATUS_CODE"] = "200"
	s.RunProgram(fmt.Sprintf(`filename r "o.txt";
filename h "h.txt";
proc http url="%s" out=r headerout=h; run;`, srv.URL))
	if hits.Load() != 0 {
		t.Fatalf("server was contacted %d times", hits.Load())
	}
	for _, f := range []string{"o.txt", "h.txt"} {
		if _, err := os.Stat(filepath.Join(s.Dir, f)); err == nil {
			t.Errorf("%s was created", f)
		}
	}
	if s.Log.Errors != 1 || !strings.Contains(logText(s), "-allow-http") {
		t.Fatalf("want one error naming -allow-http, got:\n%s", logText(s))
	}
	if _, ok := s.Macros["SYS_PROCHTTP_STATUS_CODE"]; ok {
		t.Error("stale status survived a denied call")
	}
}

func TestProcHTTPGetWritesBodyHeadersAndStatus(t *testing.T) {
	body := []byte{0, 1, 2, 0xff, 0xfe, '\r', '\n', 'x', 0}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("token") != "TOPSECRET" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Thing", "abc")
		w.Write(body)
	}))
	defer srv.Close()
	s := httpSession(t, true)
	s.RunProgram(fmt.Sprintf(`filename r "o.bin";
filename h "sub/h.txt";
proc http url="%s/data?token=TOPSECRET" out=r headerout=h; run;
data st; code=&SYS_PROCHTTP_STATUS_CODE; phrase="&SYS_PROCHTTP_STATUS_PHRASE"; run;`, srv.URL))
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", logText(s))
	}
	got, err := os.ReadFile(filepath.Join(s.Dir, "o.bin"))
	if err != nil || string(got) != string(body) {
		t.Fatalf("body = %v (%v), want %v", got, err, body)
	}
	hdr, err := os.ReadFile(filepath.Join(s.Dir, "sub", "h.txt"))
	if err != nil || !strings.HasPrefix(string(hdr), "HTTP/1.1 200 OK\n") || !strings.Contains(string(hdr), "X-Thing: abc\n") {
		t.Fatalf("header file = %q (%v)", hdr, err)
	}
	d := s.Dataset("ST")
	if d == nil || d.Rows[0][0].Num != 200 || d.Rows[0][1].Str != "OK" {
		t.Fatalf("status dataset = %+v", d)
	}
	if txt := logText(s); strings.Contains(txt, "TOPSECRET") {
		t.Errorf("log leaks the query string:\n%s", txt)
	}
}

func TestProcHTTPPostBodyAndHeaders(t *testing.T) {
	var mu sync.Mutex
	var gotMethod, gotCT, gotA, gotB, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotMethod, gotCT, gotA, gotB, gotBody = r.Method, r.Header.Get("Content-Type"), r.Header.Get("X-A"), r.Header.Get("X-B"), string(b)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	s := httpSession(t, true)
	os.WriteFile(filepath.Join(s.Dir, "in.json"), []byte(`{"from":"file"}`), 0o644)
	check := func(method, ct, a, b, body string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if gotMethod != method || gotCT != ct || gotA != a || gotB != b || gotBody != body {
			t.Errorf("got %q %q %q %q %q, want %q %q %q %q %q", gotMethod, gotCT, gotA, gotB, gotBody, method, ct, a, b, body)
		}
	}
	s.RunProgram(fmt.Sprintf(`filename r "out.txt";
proc http url="%s" method="post" in='{"a":1}' ct="application/json" out=r;
  headers 'X-A'='one', 'X-B'='two';
run;`, srv.URL))
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", logText(s))
	}
	check("POST", "application/json", "one", "two", `{"a":1}`)
	if b, _ := os.ReadFile(filepath.Join(s.Dir, "out.txt")); string(b) != "ok" {
		t.Errorf("out.txt = %q", b)
	}
	// IN= fileref, several HEADERS statements, no commas, PUT
	s.RunProgram(fmt.Sprintf(`filename body "in.json";
proc http url="%s" method=put in=body;
  headers 'X-A'='1' 'X-B'='2';
  headers "X-B"="3";
run;`, srv.URL))
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", logText(s))
	}
	check("PUT", "", "1", "2", `{"from":"file"}`)
}

func TestProcHTTPNon2xxVisibleToMacros(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer srv.Close()
	s := httpSession(t, true)
	s.RunProgram(fmt.Sprintf(`filename r "o.txt";
proc http url="%s/missing" out=r; run;
%%put CODE=&SYS_PROCHTTP_STATUS_CODE PHRASE=&SYS_PROCHTTP_STATUS_PHRASE;
%%if &SYS_PROCHTTP_STATUS_CODE = 404 %%then %%do;
  data missing; flag=1; run;
%%end;`, srv.URL))
	if s.Log.Errors > 0 {
		t.Fatalf("a valid 404 must not be an error:\n%s", logText(s))
	}
	if s.Macros["SYS_PROCHTTP_STATUS_CODE"] != "404" || s.Macros["SYS_PROCHTTP_STATUS_PHRASE"] != "Not Found" {
		t.Errorf("macros = %v", s.Macros)
	}
	if !strings.Contains(logText(s), "CODE=404 PHRASE=Not Found") {
		t.Errorf("%%put did not see the status:\n%s", logText(s))
	}
	if s.Dataset("MISSING") == nil {
		t.Error("%if on the status did not run")
	}
	if b, _ := os.ReadFile(filepath.Join(s.Dir, "o.txt")); string(b) != "nope\n" {
		t.Errorf("error body = %q", b)
	}
}

func TestProcHTTPInvalidInputsDoNoIO(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	cases := map[string]string{
		"scheme":         `proc http url="ftp://example.com/x"; run;`,
		"relative":       `proc http url="/just/a/path"; run;`,
		"junk":           `proc http url="http://[::1"; run;`,
		"missing url":    `proc http method=get; run;`,
		"method":         `proc http url="%[1]s" method=bogus; run;`,
		"unknown option": `proc http url="%[1]s" frobnicate=1; run;`,
		"bad headers":    "proc http url=\"%[1]s\"; headers 'X-A' 'v'; run;",
		"newline header": "proc http url=\"%[1]s\"; headers 'X-A'='a\nb'; run;",
		"bad name":       `proc http url="%[1]s"; headers 'X A'='v'; run;`,
		"unbound out":    `proc http url="%[1]s" out=typo; run;`,
		"unbound in":     `proc http url="%[1]s" method=post in=typo; run;`,
		"extra stmt":     `proc http url="%[1]s"; debug level=1; run;`,
	}
	for name, prog := range cases {
		t.Run(name, func(t *testing.T) {
			s := httpSession(t, true)
			s.Macros["SYS_PROCHTTP_STATUS_CODE"] = "200"
			s.Macros["SYS_PROCHTTP_STATUS_PHRASE"] = "OK"
			s.RunProgram(strings.ReplaceAll(prog, "%[1]s", srv.URL))
			if s.Log.Errors != 1 {
				t.Fatalf("want exactly one error, got log:\n%s", logText(s))
			}
			if _, ok := s.Macros["SYS_PROCHTTP_STATUS_CODE"]; ok {
				t.Error("stale status code survived a failed call")
			}
			if _, ok := s.Macros["SYS_PROCHTTP_STATUS_PHRASE"]; ok {
				t.Error("stale status phrase survived a failed call")
			}
			if entries, _ := os.ReadDir(s.Dir); len(entries) != 0 {
				t.Errorf("files created: %v", entries)
			}
		})
	}
	if hits.Load() != 0 {
		t.Fatalf("invalid programs reached the server %d times", hits.Load())
	}
}

func TestProcHTTPTimeoutAndNetworkErrors(t *testing.T) {
	// The handler never responds; it returns once the client gives up and the
	// request context is cancelled, so no sleeps are involved.
	arrived := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	s := httpSession(t, true)
	s.Macros["SYS_PROCHTTP_STATUS_CODE"] = "200"
	s.Macros["SYS_PROCHTTP_STATUS_PHRASE"] = "OK"
	if err := os.WriteFile(filepath.Join(s.Dir, "o.txt"), []byte("old body"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.RunProgram(`filename r "o.txt";`)
	err := runHTTPWith(s, &http.Client{Timeout: 100 * time.Millisecond},
		fmt.Sprintf(`proc http url="%s/slow?key=SECRETKEY" out=r; run;`, srv.URL))
	if err == nil {
		t.Fatal("a request that never completes must fail at the client deadline")
	}
	select {
	case <-arrived:
	default:
		t.Error("the request never reached the server")
	}
	if strings.Contains(err.Error(), "SECRETKEY") {
		t.Errorf("error leaks the URL query: %v", err)
	}
	if _, ok := s.Macros["SYS_PROCHTTP_STATUS_CODE"]; ok {
		t.Error("timeout left a stale status code")
	}
	if _, ok := s.Macros["SYS_PROCHTTP_STATUS_PHRASE"]; ok {
		t.Error("timeout left a stale status phrase")
	}
	if b, _ := os.ReadFile(filepath.Join(s.Dir, "o.txt")); string(b) != "old body" {
		t.Errorf("existing output file damaged by a failed request: %q", b)
	}
	if entries, _ := os.ReadDir(s.Dir); len(entries) != 1 {
		t.Errorf("stray files left behind: %v", entries)
	}

	// connection refused: a closed port is a network failure, not a status
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	s = httpSession(t, true)
	s.RunProgram(fmt.Sprintf(`proc http url="%s"; run;`, url))
	if s.Log.Errors != 1 {
		t.Fatalf("want one network error, got:\n%s", logText(s))
	}
	if _, ok := s.Macros["SYS_PROCHTTP_STATUS_CODE"]; ok {
		t.Error("network failure produced a status code")
	}
}

func TestProcHTTPPartialResponseKeepsExistingFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("partial")) // fewer bytes than declared: the connection is cut
	}))
	defer srv.Close()
	s := httpSession(t, true)
	os.WriteFile(filepath.Join(s.Dir, "o.txt"), []byte("old body"), 0o644)
	os.WriteFile(filepath.Join(s.Dir, "h.txt"), []byte("old headers"), 0o644)
	s.RunProgram(fmt.Sprintf(`filename r "o.txt";
filename h "h.txt";
proc http url="%s/x?key=SECRETKEY" out=r headerout=h; run;`, srv.URL))
	txt := logText(s)
	if s.Log.Errors != 1 || strings.Contains(txt, "SECRETKEY") {
		t.Fatalf("want one redacted error, got:\n%s", txt)
	}
	if _, ok := s.Macros["SYS_PROCHTTP_STATUS_CODE"]; ok {
		t.Error("failed transfer left a status code")
	}
	for f, want := range map[string]string{"o.txt": "old body", "h.txt": "old headers"} {
		if b, _ := os.ReadFile(filepath.Join(s.Dir, f)); string(b) != want {
			t.Errorf("%s = %q, want it untouched (%q)", f, b, want)
		}
	}
	if entries, _ := os.ReadDir(s.Dir); len(entries) != 2 {
		t.Errorf("stray files left behind: %v", entries)
	}
}

func TestProcHTTPArbitraryHeaderValues(t *testing.T) {
	want := map[string]string{
		"Authorization": "Bearer a.b-c_d=/+ ;,\"q\"",
		"X-Unicode":     "héllo wörld",
		"X-Empty":       "",
		"X-Semi":        "a=1; b=2, c",
	}
	var mu sync.Mutex
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		for k := range want {
			got[k] = r.Header.Get(k)
		}
	}))
	defer srv.Close()
	s := httpSession(t, true)
	s.RunProgram(fmt.Sprintf(`proc http url="%s";
  headers 'Authorization'='Bearer a.b-c_d=/+ ;,"q"'
          'X-Unicode'='héllo wörld', 'X-Empty'='' 'X-Semi'='a=1; b=2, c';
run;`, srv.URL))
	if s.Log.Errors > 0 {
		t.Fatalf("errors:\n%s", logText(s))
	}
	mu.Lock()
	defer mu.Unlock()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("header %s = %q, want %q", k, got[k], v)
		}
	}
	if s.Macros["SYS_PROCHTTP_STATUS_CODE"] != "200" {
		t.Errorf("status = %q", s.Macros["SYS_PROCHTTP_STATUS_CODE"])
	}
}
