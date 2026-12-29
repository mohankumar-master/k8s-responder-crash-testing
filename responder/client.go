package main

// Minimal Kubernetes REST client with a fault-injecting transport for mutating calls.

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type M = map[string]any

// Fault: at the N-th mutating call of the process's logical run, do Mode.
//
//	before : crash before the request is sent
//	after  : crash after the server has applied the request, before the reply is processed
//	lost   : request applied, reply replaced by a timeout error (no crash)
//	reject : request not applied, 503 returned (no crash)
type Fault struct {
	N    int
	Mode string
}

type Client struct {
	Base   string
	tok    string
	h      *http.Client
	n      int // mutating calls issued by this process
	faults []Fault
	first  bool // faults for the first process instance; later instances use faults[1:]
	trace  func(string)
	crash  func()
	pause  func()
	sim    func(m, p string, body any) (M, error)
}

var errTimeout = errors.New("timeout awaiting reply")

type apiErr struct {
	Code int
	Body string
}

func (e apiErr) Error() string { return fmt.Sprintf("api %d %.120s", e.Code, e.Body) }
func code(e error) int {
	var a apiErr
	if errors.As(e, &a) {
		return a.Code
	}
	return 0
}

func newClient(base string) *Client {
	c := &Client{Base: base, trace: func(string) {}}
	t := &http.Transport{MaxIdleConnsPerHost: 4}
	const d = "/var/run/secrets/kubernetes.io/serviceaccount/"
	if ca, err := os.ReadFile(d + "ca.crt"); err == nil {
		p := x509.NewCertPool()
		p.AppendCertsFromPEM(ca)
		t.TLSClientConfig = &tls.Config{RootCAs: p}
		b, _ := os.ReadFile(d + "token")
		c.tok = string(b)
	}
	c.h = &http.Client{Transport: t, Timeout: 10 * time.Second}
	return c
}

func (c *Client) raw(m, path string, body any, ct string) (M, error) {
	if c.sim != nil {
		return c.sim(m, path, body)
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	rq, _ := http.NewRequest(m, c.Base+path, rd)
	if ct == "" {
		ct = "application/json"
	}
	rq.Header.Set("Content-Type", ct)
	if c.tok != "" {
		rq.Header.Set("Authorization", "Bearer "+c.tok)
	}
	rs, err := c.h.Do(rq)
	if err != nil {
		return nil, err
	}
	defer rs.Body.Close()
	b, _ := io.ReadAll(rs.Body)
	if rs.StatusCode >= 300 {
		return nil, apiErr{rs.StatusCode, string(b)}
	}
	var o M
	json.Unmarshal(b, &o)
	return o, nil
}
func (c *Client) Get(p string) (M, error) { return c.raw("GET", p, nil, "") }

// Do issues a mutating call and is the only place where faults are injected.
func (c *Client) Do(m, path string, body any, ct string) (M, error) {
	c.n++
	mode := ""
	for _, f := range c.faults {
		if f.N == c.n {
			mode = f.Mode
		}
	}
	short := path[strings.LastIndex(path, "/")+1:]
	switch mode {
	case "before":
		c.trace(fmt.Sprintf("FAULT before %d %s %s", c.n, m, short))
		c.crash()
	case "stale", "stalecrash": // this process is paused here while a second responder handles the same incident
		c.trace(fmt.Sprintf("FAULT stale %d %s %s", c.n, m, short))
		c.pause()
	case "reject":
		c.trace(fmt.Sprintf("FAULT reject %d %s %s", c.n, m, short))
		return nil, apiErr{503, "injected"}
	}
	o, err := c.raw(m, path, body, ct)
	c.trace(fmt.Sprintf("CALL %d %s %s -> %d", c.n, m, path, code(err)))
	switch mode {
	case "after", "stalecrash":
		c.trace(fmt.Sprintf("FAULT after %d", c.n))
		c.crash()
	case "lost":
		c.trace(fmt.Sprintf("FAULT lost %d", c.n))
		return nil, errTimeout
	}
	return o, err
}

const mp = "application/merge-patch+json"

func (c *Client) Patch(p string, b any) (M, error) { return c.Do("PATCH", p, b, mp) }
func (c *Client) Post(p string, b any) (M, error)  { return c.Do("POST", p, b, "") }
func (c *Client) Delete(p string, b any) error     { _, e := c.Do("DELETE", p, b, ""); return e }

// parse "3:after;2:lost" : i-th element applies to the i-th process instance
func parseFaults(s string, instance int) []Fault {
	parts := strings.Split(s, ";")
	if s == "" || instance >= len(parts) || parts[instance] == "" {
		return nil
	}
	var out []Fault
	for _, x := range strings.Split(parts[instance], ",") {
		a := strings.SplitN(x, ":", 2)
		n, _ := strconv.Atoi(a[0])
		out = append(out, Fault{n, a[1]})
	}
	return out
}

func dig(o any, ks ...string) any {
	for _, k := range ks {
		m, ok := o.(M)
		if !ok {
			return nil
		}
		o = m[k]
	}
	return o
}
func str(o any, ks ...string) string { s, _ := dig(o, ks...).(string); return s }
func list(o any, ks ...string) []any { s, _ := dig(o, ks...).([]any); return s }
