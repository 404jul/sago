package sas

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func init() { RegisterProc("HTTP", bpHTTP) }

// httpDefaultTimeout bounds a whole request, including reading the response
// body, so that an unresponsive server cannot hang a program.
const httpDefaultTimeout = 30 * time.Second

var httpMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true, "HEAD": true, "OPTIONS": true}

var httpOptions = map[string]bool{
	"URL": true, "METHOD": true, "OUT": true, "IN": true, "CT": true, "HEADEROUT": true,
}

// httpRedact drops credentials, query and fragment so that URLs are safe to log.
func httpRedact(u *url.URL) string {
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// httpHeaders parses the pairs of a HEADERS statement: 'Name'='value' with or
// without separating commas.
func httpHeaders(st *Stmt) ([][2]string, error) {
	var out [][2]string
	toks := st.Toks[1:]
	for i := 0; i < len(toks); {
		if toks[i].IsOp(",") {
			i++
			continue
		}
		if i+2 >= len(toks) || toks[i].Kind != TString && toks[i].Kind != TIdent || !toks[i+1].IsOp("=") || toks[i+2].Kind != TString {
			return nil, fmt.Errorf("HEADERS statement expects 'name'='value' pairs.")
		}
		name, val := toks[i].Text, toks[i+2].Text
		if name == "" || strings.IndexFunc(name, func(r rune) bool { return r <= ' ' || r >= 127 || strings.ContainsRune("()<>@,;:\\\"/[]?={}", r) }) >= 0 {
			return nil, fmt.Errorf("Invalid HTTP header name '%s'.", name)
		}
		if strings.ContainsAny(val, "\r\n\x00") {
			return nil, fmt.Errorf("Invalid value for HTTP header '%s'.", name)
		}
		out = append(out, [2]string{name, val})
		i += 3
	}
	return out, nil
}

// httpFile resolves an OUT=/HEADEROUT= option to a path. A bare name must be an
// assigned fileref so that a misspelled fileref never creates a stray file.
func httpFile(s *Session, o *Opts, key string) (string, error) {
	op, ok := o.Get(key)
	if !ok {
		return "", nil
	}
	if !op.Eq || len(op.Val) != 1 || op.Val[0].Kind == TNumber || op.Val[0].Kind == TOp || op.Val[0].Text == "" {
		return "", fmt.Errorf("%s= requires a fileref or a quoted file path.", key)
	}
	v := op.Val[0]
	if v.Kind == TIdent {
		if _, ok := s.Filerefs[v.Upper()]; !ok {
			return "", fmt.Errorf("Fileref %s is not assigned.", v.Upper())
		}
	}
	return bpOutputPath(s, v.Text), nil
}

// httpPayload is a request body that can be opened again, which the HTTP
// client needs to follow a 307/308 redirect.
type httpPayload struct {
	open func() (io.ReadCloser, error)
	size int64
}

// httpBody returns the request body given by IN=: a fileref, a quoted literal
// or a parenthesized list of quoted literals that is concatenated. A fileref
// is streamed from disk, never read into memory. It returns nil without IN=.
func httpBody(s *Session, o *Opts) (*httpPayload, error) {
	op, ok := o.Get("IN")
	if !ok {
		return nil, nil
	}
	if !op.Eq || len(op.Val) == 0 {
		return nil, fmt.Errorf("IN= requires a fileref or a quoted string.")
	}
	if len(op.Val) == 1 && op.Val[0].Kind == TIdent {
		v := op.Val[0]
		if _, ok := s.Filerefs[v.Upper()]; !ok {
			return nil, fmt.Errorf("Fileref %s is not assigned.", v.Upper())
		}
		path, err := s.ResolvePath(v.Text)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("Cannot read file %s: %v.", path, err)
		}
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("Cannot read file %s: not a regular file.", path)
		}
		return &httpPayload{
			size: fi.Size(),
			open: func() (io.ReadCloser, error) {
				f, err := os.Open(path)
				if err != nil {
					return nil, fmt.Errorf("Cannot read file %s: %v.", path, err)
				}
				return f, nil
			},
		}, nil
	}
	var b strings.Builder
	for _, t := range op.Inner() {
		if t.Kind != TString {
			return nil, fmt.Errorf("IN= requires a fileref or a quoted string.")
		}
		b.WriteString(t.Text)
	}
	lit := b.String()
	return &httpPayload{
		size: int64(len(lit)),
		open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(lit)), nil },
	}, nil
}

// httpNetErr describes a failed request without the URL's query or credentials.
func httpNetErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		u, perr := url.Parse(ue.URL)
		target := ue.URL
		if perr == nil {
			target = httpRedact(u)
		}
		return fmt.Errorf("HTTP request to %s failed: %v.", target, ue.Err)
	}
	return fmt.Errorf("HTTP request failed: %v.", err)
}

// httpStaged is a file written next to its destination and moved into place by
// commit, so a failed or partial transfer never truncates an existing file.
type httpStaged struct {
	f    *os.File
	path string
}

func httpStage(path string) (*httpStaged, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("Cannot write file %s: %v.", path, err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".sago-http-*")
	if err != nil {
		return nil, fmt.Errorf("Cannot write file %s: %v.", path, err)
	}
	return &httpStaged{f: f, path: path}, nil
}

// abort discards the staged file; it is a no-op once committed.
func (st *httpStaged) abort() {
	if st.f == nil {
		return
	}
	st.f.Close()
	os.Remove(st.f.Name())
	st.f = nil
}

func (st *httpStaged) commit() error {
	f := st.f
	st.f = nil
	err := f.Chmod(0o644)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), st.path)
	}
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("Cannot write file %s: %v.", st.path, err)
	}
	return nil
}

func bpHTTP(s *Session, p *ProcStep) error {
	return runHTTP(s, p, &http.Client{Timeout: httpDefaultTimeout})
}

func runHTTP(s *Session, p *ProcStep, client *http.Client) error {
	delete(s.Macros, "SYS_PROCHTTP_STATUS_CODE")
	delete(s.Macros, "SYS_PROCHTTP_STATUS_PHRASE")
	if !s.AllowHTTP {
		return fmt.Errorf("PROC HTTP is disabled: it makes network requests. Run sago with the -allow-http command-line option to enable it.")
	}
	o := p.Opts
	for _, op := range o.List {
		if !httpOptions[op.Key] {
			return fmt.Errorf("PROC HTTP option %s is not supported.", op.Key)
		}
	}
	var headers [][2]string
	for _, st := range p.Body {
		switch k := st.Keyword(); k {
		case "HEADERS":
			h, err := httpHeaders(st)
			if err != nil {
				return err
			}
			headers = append(headers, h...)
		case "", "RUN", "QUIT":
		default:
			return fmt.Errorf("PROC HTTP statement %s is not supported.", k)
		}
	}

	rawURL := strings.TrimSpace(o.Str("URL", ""))
	if rawURL == "" {
		return fmt.Errorf("URL= is required.")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("URL= is not a valid URL.")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("URL= must be an absolute http or https URL.")
	}
	method := "GET"
	if op, ok := o.Get("METHOD"); ok {
		method = strings.ToUpper(op.Str())
		if !op.Eq || !httpMethods[method] {
			return fmt.Errorf("METHOD= must be one of GET, POST, PUT, DELETE, PATCH, HEAD or OPTIONS.")
		}
	}
	outPath, err := httpFile(s, o, "OUT")
	if err != nil {
		return err
	}
	headPath, err := httpFile(s, o, "HEADEROUT")
	if err != nil {
		return err
	}
	payload, err := httpBody(s, o)
	if err != nil {
		return err
	}
	ct := o.Str("CT", "")
	if strings.ContainsAny(ct, "\r\n\x00") {
		return fmt.Errorf("Invalid CT= value.")
	}

	req, err := http.NewRequest(method, u.String(), nil)
	if err != nil {
		return fmt.Errorf("URL= is not a valid URL.")
	}
	if payload != nil {
		if payload.size == 0 {
			req.Body = http.NoBody
		} else {
			body, err := payload.open()
			if err != nil {
				return err
			}
			req.Body = body
			req.ContentLength = payload.size
			req.GetBody = payload.open
		}
	}
	for _, h := range headers {
		if strings.EqualFold(h[0], "Host") {
			req.Host = h[1]
		} else {
			req.Header.Add(h[0], h[1])
		}
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}

	resp, err := client.Do(req)
	if err != nil {
		return httpNetErr(err)
	}
	defer resp.Body.Close()

	// The response is staged so that a transfer that fails part-way leaves any
	// existing OUT= and HEADEROUT= files untouched. An unrequested body is not read.
	var out, head *httpStaged
	defer func() {
		if out != nil {
			out.abort()
		}
		if head != nil {
			head.abort()
		}
	}()
	if outPath != "" {
		if out, err = httpStage(outPath); err != nil {
			return err
		}
		if _, err := io.Copy(out.f, resp.Body); err != nil {
			return fmt.Errorf("Cannot save the HTTP response from %s: %v.", httpRedact(u), err)
		}
	}
	if headPath != "" {
		if head, err = httpStage(headPath); err != nil {
			return err
		}
		var hb strings.Builder
		fmt.Fprintf(&hb, "%s %s\n", resp.Proto, resp.Status)
		keys := make([]string, 0, len(resp.Header))
		for k := range resp.Header {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, v := range resp.Header[k] {
				fmt.Fprintf(&hb, "%s: %s\n", k, v)
			}
		}
		if _, err := head.f.WriteString(hb.String()); err != nil {
			return fmt.Errorf("Cannot write file %s: %v.", headPath, err)
		}
	}

	code := strconv.Itoa(resp.StatusCode)
	phrase := strings.TrimSpace(strings.TrimPrefix(resp.Status, code))
	if phrase == "" {
		phrase = http.StatusText(resp.StatusCode)
	}
	s.Macros["SYS_PROCHTTP_STATUS_CODE"] = code
	s.Macros["SYS_PROCHTTP_STATUS_PHRASE"] = phrase
	s.Log.Notef(p.Line, "PROC HTTP %s %s returned %s %s.", method, httpRedact(u), code, phrase)

	if head != nil {
		if err := head.commit(); err != nil {
			return err
		}
	}
	if out != nil {
		return out.commit()
	}
	return nil
}
