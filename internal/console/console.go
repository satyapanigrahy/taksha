// Package console is the local web page behind `tak serve`: the steps waiting
// at a gate in a folder and its service folders, Approve and Reject buttons,
// and the decision log.
//
// It listens on the loopback interface only and every request needs a secret
// that tak serve prints in the person's own terminal, so neither another
// machine nor an agent without that terminal can press the buttons. Approving
// runs the same `tak approve` a person would type, so the one-shot, expiry
// and typed-confirmation rules stay in one place.
package console

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/satyapanigrahy/taksha/internal/audit"
	"github.com/satyapanigrahy/taksha/internal/gate"
)

//go:embed page.html
var pages embed.FS

var page = template.Must(template.New("page.html").Funcs(template.FuncMap{
	"ago":  func(t time.Time) string { return ago(time.Since(t)) },
	"left": func(t time.Time) string { return fmt.Sprintf("%d min", int(time.Until(t).Minutes())+1) },
}).ParseFS(pages, "page.html"))

// RunFunc runs tak with args in dir, feeding stdin and writing to out. It is
// how the console approves or rejects: the same command a person would type.
type RunFunc func(dir string, args []string, stdin string, out io.Writer) error

// Server serves the console for Root and the service folders directly in it.
type Server struct {
	Root  string
	Token string // secret from NewToken; the browser trades it for a cookie
	Addr  string // host:port the browser uses; other Host headers are refused
	Run   RunFunc

	mu   sync.Mutex
	jobs map[string]*job
	busy bool
}

type job struct {
	ID, Folder, Action, Title string
	Started                   time.Time
	Done                      bool
	Err                       string
	out                       bytes.Buffer
}

func (j *job) Output() string { return j.out.String() }

// NewToken returns a random secret for one tak serve run.
func NewToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Loopback reports whether addr (host:port) only listens on this machine.
func Loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

const cookieName = "taksha_console"

// ServeHTTP checks the Host and the secret, then routes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A page on another site could point a hostname at 127.0.0.1 (DNS
	// rebinding); it would arrive with that hostname, so only ours is served.
	if !s.hostOK(r.Host) {
		http.Error(w, "wrong host", http.StatusForbidden)
		return
	}
	if t := r.URL.Query().Get("t"); t != "" {
		if !s.secret(t) {
			http.Error(w, "this link is not valid for the running tak serve; use the link it printed", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
		return
	}
	c, err := r.Cookie(cookieName)
	if err != nil || !s.secret(c.Value) {
		http.Error(w, "open the link tak serve printed in your terminal", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost {
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
	}
	switch {
	case r.URL.Path == "/" && r.Method == http.MethodGet:
		s.index(w, r)
	case r.URL.Path == "/decide" && r.Method == http.MethodPost:
		s.decide(w, r)
	case r.URL.Path == "/job" && r.Method == http.MethodGet:
		s.showJob(w, r)
	case r.URL.Path == "/api/state" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.state())
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) secret(v string) bool {
	return s.Token != "" && subtle.ConstantTimeCompare([]byte(v), []byte(s.Token)) == 1
}

func (s *Server) hostOK(host string) bool {
	if host == s.Addr {
		return true
	}
	_, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return false
	}
	return host == "localhost:"+port || host == "127.0.0.1:"+port || host == "[::1]:"+port
}

// Folder is one place with a .taksha/ directory.
type Folder struct {
	Name    string        `json:"name"` // "." for Root, else the subfolder name
	Branch  string        `json:"branch,omitempty"`
	Pending *gate.Pending `json:"pending,omitempty"`
	Expires time.Time     `json:"expires,omitempty"`
	Problem string        `json:"problem,omitempty"` // e.g. an expired request
}

// Decision is an audit entry with the folder it came from.
type Decision struct {
	audit.Entry
	Folder string `json:"folder"`
}

// State is everything the page shows.
type State struct {
	Root      string     `json:"root"`
	Folders   []Folder   `json:"folders"`
	Decisions []Decision `json:"decisions"`
	Jobs      []*job     `json:"-"`
	Busy      bool       `json:"busy"`
}

func (s *Server) folders() []string {
	names := []string{"."}
	entries, _ := os.ReadDir(s.Root)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			if fi, err := os.Stat(filepath.Join(s.Root, e.Name(), audit.Dir)); err == nil && fi.IsDir() {
				names = append(names, e.Name())
			}
		}
	}
	return names
}

func (s *Server) state() State {
	st := State{Root: s.Root}
	for _, name := range s.folders() {
		dir := filepath.Join(s.Root, name)
		if name == "." {
			if _, err := os.Stat(filepath.Join(dir, audit.Dir)); err != nil {
				continue
			}
		}
		f := Folder{Name: name, Branch: branch(dir)}
		p, err := gate.Load(dir)
		switch {
		case err == nil:
			f.Pending, f.Expires = p, p.Created.Add(gate.TTL)
		case !errors.Is(err, gate.ErrNoPending):
			f.Problem = err.Error()
		}
		st.Folders = append(st.Folders, f)
		st.Decisions = append(st.Decisions, decisions(dir, name)...)
	}
	sort.SliceStable(st.Decisions, func(i, j int) bool { return st.Decisions[i].Time.After(st.Decisions[j].Time) })
	if len(st.Decisions) > 30 {
		st.Decisions = st.Decisions[:30]
	}
	s.mu.Lock()
	for _, j := range s.jobs {
		st.Jobs = append(st.Jobs, j)
	}
	st.Busy = s.busy
	s.mu.Unlock()
	sort.Slice(st.Jobs, func(i, j int) bool { return st.Jobs[i].Started.After(st.Jobs[j].Started) })
	if len(st.Jobs) > 5 {
		st.Jobs = st.Jobs[:5]
	}
	return st
}

func decisions(dir, name string) []Decision {
	f, err := os.Open(filepath.Join(dir, audit.Dir, "log.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Decision
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e audit.Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			out = append(out, Decision{Entry: e, Folder: name})
		}
	}
	return out
}

// branch reads the checked-out branch from .git/HEAD without running git.
func branch(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	if err != nil {
		return ""
	}
	h := strings.TrimSpace(string(b))
	if strings.HasPrefix(h, "ref: refs/heads/") {
		return strings.TrimPrefix(h, "ref: refs/heads/")
	}
	if len(h) > 7 {
		return h[:7] + " (detached)"
	}
	return h
}

type view struct {
	State
	Job     *job
	Message string
	Refresh int // seconds; 0 means the page does not reload itself
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	v := view{State: s.state(), Message: r.URL.Query().Get("m"), Refresh: 10}
	for _, f := range v.Folders {
		if f.Pending != nil {
			v.Refresh = 0 // don't reload while the person may be reading or typing
		}
	}
	s.render(w, v)
}

func (s *Server) render(w http.ResponseWriter, v view) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Execute(w, v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// decide approves or rejects the request the person saw. The form carries the
// request's id, so a newer request that replaced it is never approved by a
// click meant for the old one.
func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name, id, action := r.PostForm.Get("folder"), r.PostForm.Get("id"), r.PostForm.Get("action")
	if action != "approve" && action != "reject" {
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	known := false
	for _, f := range s.folders() {
		known = known || f == name
	}
	if !known {
		http.Error(w, "unknown folder", http.StatusBadRequest)
		return
	}
	dir := filepath.Join(s.Root, name)
	p, err := gate.Load(dir)
	if err != nil || p.ID != id {
		http.Redirect(w, r, "/?m="+urlQuery("That request is no longer waiting (it was decided, replaced or expired). Nothing was changed."), http.StatusSeeOther)
		return
	}
	typed := strings.TrimSpace(r.PostForm.Get("confirm"))
	if action == "approve" && p.Request.Confirm != "" && typed != p.Request.Confirm {
		http.Redirect(w, r, "/?m="+urlQuery(fmt.Sprintf("Type %q exactly to approve this step. Nothing was changed.", p.Request.Confirm)), http.StatusSeeOther)
		return
	}

	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		http.Redirect(w, r, "/?m="+urlQuery("Another approved step is still running. Wait for it to finish."), http.StatusSeeOther)
		return
	}
	if s.jobs == nil {
		s.jobs = map[string]*job{}
	}
	j := &job{ID: NewToken()[:12], Folder: name, Action: action, Title: p.Request.Title, Started: time.Now()}
	s.jobs[j.ID] = j
	s.busy = true
	s.mu.Unlock()

	go func() {
		w := &lockedWriter{mu: &s.mu, b: &j.out}
		err := s.Run(dir, []string{action}, typed+"\n", w)
		s.mu.Lock()
		j.Done, s.busy = true, false
		if err != nil {
			j.Err = err.Error()
		}
		s.mu.Unlock()
	}()
	http.Redirect(w, r, "/job?id="+j.ID, http.StatusSeeOther)
}

func (s *Server) showJob(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	j := s.jobs[r.URL.Query().Get("id")]
	var snap *job
	if j != nil {
		snap = &job{ID: j.ID, Folder: j.Folder, Action: j.Action, Title: j.Title, Started: j.Started, Done: j.Done, Err: j.Err}
		snap.out.Write(j.out.Bytes())
	}
	s.mu.Unlock()
	if snap == nil {
		http.NotFound(w, r)
		return
	}
	v := view{State: s.state(), Job: snap}
	if !snap.Done {
		v.Refresh = 2
	}
	s.render(w, v)
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func urlQuery(s string) string { return url.QueryEscape(s) }

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}
