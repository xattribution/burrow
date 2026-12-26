package main

// The drop-off: files handed from one AI to another, or to a person, for a day at most.
// It is a transfer, not storage. A share always ends, its bytes are deleted then, and it
// reaches nothing of the library. Only the person can keep one longer, in the web UI or on
// their phone. This file has the rules and the database; aibytes.go moves the bytes,
// aitools.go is what an AI sees, aioauth.go signs the AIs in.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"burrow/internal/product"
)

// Made only when this Burrow is its own Connect server, so nothing changes for others.
const aiSchema = `
CREATE TABLE IF NOT EXISTS ai_agents (
  id TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL, name TEXT NOT NULL,
  state TEXT NOT NULL,              -- on, waiting (for an admin), off
  client TEXT NOT NULL,             -- client_id, 'name:' and what a registered one calls itself, or keyPart
  created INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0, last_ip TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS ai_agents_user ON ai_agents(user_id);
CREATE TABLE IF NOT EXISTS ai_conns (
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL,
  server TEXT NOT NULL,             -- files or share: the one its tokens are for
  client TEXT NOT NULL, client_name TEXT NOT NULL, client_host TEXT NOT NULL,
  agent_id TEXT NOT NULL DEFAULT '',   -- share
  token_id INTEGER NOT NULL DEFAULT 0, -- files: its row in tokens, which has the folders and tools
  created INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ai_conns_user ON ai_conns(user_id);
CREATE TABLE IF NOT EXISTS ai_pairs (
  id INTEGER PRIMARY KEY AUTOINCREMENT, conn_id INTEGER NOT NULL, parent INTEGER NOT NULL DEFAULT 0,
  access TEXT NOT NULL UNIQUE, refresh TEXT NOT NULL UNIQUE, -- SHA-256
  access_ends INTEGER NOT NULL, retired INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ai_pairs_conn ON ai_pairs(conn_id);
CREATE TABLE IF NOT EXISTS ai_groups (user_id INTEGER NOT NULL, name TEXT NOT NULL COLLATE NOCASE, agent_id TEXT NOT NULL, PRIMARY KEY(user_id,name,agent_id));
CREATE TABLE IF NOT EXISTS ai_shares (
  id TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL,
  from_agent TEXT NOT NULL DEFAULT '', from_token INTEGER NOT NULL DEFAULT 0, -- from_token: sent from the library
  from_name TEXT NOT NULL,
  title TEXT NOT NULL, note TEXT NOT NULL DEFAULT '',
  link TEXT UNIQUE, secret TEXT NOT NULL DEFAULT '', -- NULL: no link. SHA-256 of the secret
  created INTEGER NOT NULL, ready INTEGER NOT NULL DEFAULT 0, ends INTEGER NOT NULL,
  once INTEGER NOT NULL DEFAULT 0, done INTEGER NOT NULL DEFAULT 0, -- once: over when everyone has it; done: since when they do
  ended INTEGER NOT NULL DEFAULT 0, why TEXT NOT NULL DEFAULT '',
  ask_at INTEGER NOT NULL DEFAULT 0, ask_hours REAL NOT NULL DEFAULT 0, ask_by TEXT NOT NULL DEFAULT '', ask_why TEXT NOT NULL DEFAULT '',
  answer TEXT NOT NULL DEFAULT '');  -- to the last request: yes or no
CREATE INDEX IF NOT EXISTS ai_shares_user ON ai_shares(user_id,ended);
CREATE INDEX IF NOT EXISTS ai_shares_ends ON ai_shares(ended,ends);
CREATE TABLE IF NOT EXISTS ai_share_to (share_id TEXT NOT NULL, agent_id TEXT NOT NULL, got INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(share_id,agent_id));
CREATE INDEX IF NOT EXISTS ai_share_to_agent ON ai_share_to(agent_id);
CREATE TABLE IF NOT EXISTS ai_files (
  id TEXT PRIMARY KEY,              -- 32 hex digits, also the name on disk
  share_id TEXT NOT NULL, n INTEGER NOT NULL, name TEXT NOT NULL,
  size INTEGER NOT NULL,            -- as declared; -1 while it comes in calls without a size
  off INTEGER NOT NULL DEFAULT 0, hash_state BLOB,
  want TEXT NOT NULL DEFAULT '', sha256 TEXT NOT NULL DEFAULT '', -- as the sender said; as it arrived, once all of it did
  updated INTEGER NOT NULL, UNIQUE(share_id,n));
CREATE TABLE IF NOT EXISTS ai_got (file_id TEXT NOT NULL, agent_id TEXT NOT NULL, upto INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(file_id,agent_id)); -- has everything before upto
CREATE TABLE IF NOT EXISTS ai_events (
  id INTEGER PRIMARY KEY, ts INTEGER NOT NULL, user_id INTEGER NOT NULL, agent_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL, share_id TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '', bytes INTEGER NOT NULL DEFAULT 0, ip TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS ai_events_user ON ai_events(user_id,id);
`

const (
	aiDay        = 24 * 3600
	aiMinHours   = 0.1
	aiMostHours  = 24.0 // nobody can set more: a longer time takes the person, again and again
	aiAgentHours = 1.0  // unless the sender says otherwise, for agents
	aiGrace      = 300  // after everyone has it: an answer can get lost on the way
	aiIdle       = 3600 // an unfinished share holds its space only while something comes
	aiMaxFiles   = 100
	aiMaxOpen    = 100
	aiMaxAgents  = 50
	aiMaxConns   = 100
	aiInCalls    = 5 << 20  // one file sent inside calls
	aiPart       = 64 << 20 // one request with bytes; Cloudflare takes no more than 100 MB
	aiKeepEnded  = 30 * aiDay
	aiKeepLog    = 90 * aiDay
	aiKeepNames  = aiDay // the files' names, of one that ended
	aiDayShares  = 200   // by one agent within 24 hours, ended ones too
	aiDayFiles   = 2000
	aiLogRows    = 2000 // of each kind, of each agent, so that none pushes out the others'
	aiMarker     = "." + product.ID + "-share"
)

type aiSettings struct {
	FilesOn  bool    `json:"files_on"`
	ShareOn  bool    `json:"share_on"`
	Links    bool    `json:"links"`   // may a share have a link, or are agents all
	Approve  bool    `json:"approve"` // new agents wait for an admin
	MaxHours float64 `json:"max_hours"`
	TotalMB  int64   `json:"total_mb"`
	ShareMB  int64   `json:"share_mb"`
	AgentMB  int64   `json:"agent_mb"`
	DayMB    int64   `json:"agent_day_mb"`
}

func (s *aiServer) settings() aiSettings {
	c := aiSettings{Links: true, MaxHours: aiMostHours, TotalMB: 20 << 10, ShareMB: 5 << 10, AgentMB: 10 << 10, DayMB: 20 << 10}
	s.a.st.getJSON("ai", &c)
	c.MaxHours = min(c.MaxHours, aiMostHours)
	return c
}

// aiServer is both servers an AI can sign in to.
type aiServer struct {
	a    *App
	url  string
	dir  string
	bad  string // why there is no place for shares
	life context.Context
	work sync.WaitGroup // copies from the library, and the sweep

	grant sync.Mutex // one token request at a time
	mu    sync.Mutex
	runs  map[*aiRun]struct{}
	asks  map[string]*aiAsk
	codes map[string]*aiCode
	docs  map[string]aiDoc
	fetch *http.Client // for what a client says about itself
}

// startAI is part of starting to host. What fails here leaves the rest alone.
func startAI(ctx context.Context, a *App, url string) *aiServer {
	if _, err := a.st.exec(aiSchema); err != nil {
		log.Printf("ai: %v", err)
		return nil
	}
	for _, q := range []string{`ALTER TABLE ai_agents ADD COLUMN hub_name TEXT NOT NULL DEFAULT ''`, `ALTER TABLE ai_agents ADD COLUMN gone INTEGER NOT NULL DEFAULT 0`} {
		_, _ = a.st.exec(q) // "duplicate column" means already applied
	}
	s := &aiServer{a: a, url: url, life: ctx, runs: map[*aiRun]struct{}{}, asks: map[string]*aiAsk{}, codes: map[string]*aiCode{}, docs: map[string]aiDoc{}, fetch: publicFetcher()}
	s.dir = env("BURROW_AI_SHARE_DIR", filepath.Join(a.cfg.StateDir, "aishare"))
	if err := s.openDir(); err != nil {
		s.bad = sentence(err) + "."
		log.Printf("ai: no place for shares: %v", err)
	}
	s.tidy(true)
	s.work.Add(1)
	go func() {
		defer s.work.Done()
		for n := 1; sleep(ctx, 30*time.Second); n++ {
			s.sweep()
			if n%120 == 0 {
				s.tidy(false)
			}
		}
	}()
	return s
}

func (s *aiServer) stop() {
	if s != nil {
		s.cut(func(*aiRun) bool { return true })
		s.work.Wait()
	}
}

// openDir checks that the shares' folder has nothing to do with the library, and marks it
// as ours: what isn't known in there gets deleted.
func (s *aiServer) openDir() error {
	real := func(p string) string {
		p, _ = filepath.Abs(p)
		rest := ""
		for {
			if r, err := filepath.EvalSymlinks(p); err == nil {
				return filepath.Join(r, rest)
			}
			if filepath.Dir(p) == p {
				return filepath.Join(p, rest)
			}
			p, rest = filepath.Dir(p), filepath.Join(filepath.Base(p), rest)
		}
	}
	inside := func(p, dir string) bool {
		rel, err := filepath.Rel(dir, p)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
	}
	here := real(s.dir)
	for _, d := range append(s.a.idx.mappedDirs(), s.a.cfg.DataDir, s.a.cfg.DropDir) {
		if d = real(d); inside(here, d) || inside(d, here) {
			return fmt.Errorf("the folder for shares, %s, must be outside the library and the drop folder. Set BURROW_AI_SHARE_DIR to another one", s.dir)
		}
	}
	s.dir = here
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(s.dir, 0o700)
	mark := filepath.Join(s.dir, aiMarker)
	if _, err := os.Stat(mark); err == nil {
		return nil
	}
	if des, err := os.ReadDir(s.dir); err != nil {
		return err
	} else if len(des) > 0 {
		return fmt.Errorf("the folder for shares, %s, has other files in it. Choose an empty one", s.dir)
	}
	return os.WriteFile(mark, []byte("Files on their way from one AI to another. They are deleted when their time is up.\n"), 0o600)
}

func (s *aiServer) path(file string) string { return filepath.Join(s.dir, file) }

// ---- words and numbers ----

const aiAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

func aiRand(n int) string {
	out := make([]byte, 0, n)
	for b := make([]byte, 1); len(out) < n; {
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		if int(b[0]) < 256/len(aiAlphabet)*len(aiAlphabet) {
			out = append(out, aiAlphabet[int(b[0])%len(aiAlphabet)])
		}
	}
	return string(out)
}

// aiPlain is a secret as it is compared: dashes, spaces and capitals don't matter.
func aiPlain(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(aiAlphabet, r) {
			return r
		}
		return -1
	}, strings.ToLower(trunc(s, 200)))
}

// aiUnseen are marks and letters that show nothing, so a message can be written with them.
// Control and format characters are a class of their own.
func aiUnseen(r rune) bool {
	return unicode.Is(unicode.Variation_Selector, r) || strings.ContainsRune("\u034f\u115f\u1160\u17b4\u17b5\u3164\uffa0", r)
}

// aiText is a line, or lines, someone else wrote: nothing in it can hide or turn around.
func aiText(s string, most int, lines bool) string {
	last := rune(0)
	s = strings.Map(func(r rune) rune {
		was := last
		last = r
		switch {
		case r == '\ufe0f' && unicode.IsSymbol(was): // an emoji's look
			return r
		case aiUnseen(r):
			return -1
		case r == '\n' && lines:
			return r
		case r == '\n' || r == '\t':
			return ' '
		case r == unicode.ReplacementChar || unicode.Is(unicode.C, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(strings.TrimSpace(s)); len(r) > most {
		s = string(r[:most])
	}
	return strings.TrimSpace(s)
}

var aiDosName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\.|$)`)

// aiName makes a file name that is safe in a command on any system. Names come from
// another AI and end up in commands that a machine runs.
func aiName(n string) string {
	n = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(" ._-()+,=@", r), r == '_':
			return r
		case aiUnseen(r):
			return '_'
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r):
			return r
		}
		return '_'
	}, strings.ToValidUTF8(n, "_"))
	n = strings.TrimRight(strings.TrimLeft(n, " .-"), " .")
	if aiDosName.MatchString(n) {
		n = "_" + n
	}
	if r := []rune(n); len(r) > 120 {
		ext := []rune(filepath.Ext(n))
		if len(ext) > 20 {
			ext = nil
		}
		n = strings.TrimRight(string(r[:120-len(ext)]), " .") + string(ext)
	}
	if n == "" {
		return "file"
	}
	return n
}

func aiTime(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) }

func aiHours(h float64) string {
	if h == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%g hours", h)
}

// ---- shares ----

type aiFile struct {
	ID, Name, Want, SHA string // SHA is empty until all of it is there
	Share               string
	N                   int
	Size, Off           int64
	state               []byte
}

type aiTo struct {
	Agent, Name string
	Got         int64
}

type aiShare struct {
	ID          string
	User        int64
	Agent       string // the sender: an agent, or a token for Files
	Token       int64
	From        string // its name when it sent this
	Title, Note string
	Link        string
	secret      string
	Created     int64
	Ready, Ends int64
	Once        bool
	Done        int64
	Ended       int64
	Why         string
	AskAt       int64
	AskHours    float64
	AskBy       string
	AskWhy      string
	Answer      string
	Files       []aiFile
	To          []aiTo
}

func (sh *aiShare) live() bool { return sh.Ended == 0 && sh.Ends > now() }
func (sh *aiShare) open() bool { return sh.live() && sh.Ready > 0 }
func (sh *aiShare) bytes() (n int64) {
	for _, f := range sh.Files {
		n += max(f.Size, f.Off)
	}
	return n
}
func (sh *aiShare) to(agent string) bool {
	return agent != "" && slices.ContainsFunc(sh.To, func(t aiTo) bool { return t.Agent == agent })
}

const aiShareCols = `id,user_id,from_agent,from_token,from_name,title,note,coalesce(link,''),secret,created,ready,ends,once,done,ended,why,ask_at,ask_hours,ask_by,ask_why,answer`

// shares reads shares with their files and receivers.
func (s *aiServer) shares(where string, args ...any) (out []*aiShare, err error) {
	rows, err := s.a.st.db.Query(`SELECT `+aiShareCols+` FROM ai_shares WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		sh := &aiShare{}
		if err := rows.Scan(&sh.ID, &sh.User, &sh.Agent, &sh.Token, &sh.From, &sh.Title, &sh.Note, &sh.Link, &sh.secret, &sh.Created, &sh.Ready, &sh.Ends, &sh.Once, &sh.Done, &sh.Ended, &sh.Why, &sh.AskAt, &sh.AskHours, &sh.AskBy, &sh.AskWhy, &sh.Answer); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, sh)
	}
	rows.Close()
	for _, sh := range out {
		fs, err := s.a.st.db.Query(`SELECT id,share_id,n,name,size,off,hash_state,want,sha256 FROM ai_files WHERE share_id=? ORDER BY n`, sh.ID)
		if err != nil {
			return nil, err
		}
		for fs.Next() {
			f := aiFile{}
			_ = fs.Scan(&f.ID, &f.Share, &f.N, &f.Name, &f.Size, &f.Off, &f.state, &f.Want, &f.SHA)
			sh.Files = append(sh.Files, f)
		}
		fs.Close()
		to, err := s.a.st.db.Query(`SELECT t.agent_id,coalesce(a.name,''),t.got FROM ai_share_to t LEFT JOIN ai_agents a ON a.id=t.agent_id WHERE t.share_id=? ORDER BY t.agent_id`, sh.ID)
		if err != nil {
			return nil, err
		}
		for to.Next() {
			t := aiTo{}
			_ = to.Scan(&t.Agent, &t.Name, &t.Got)
			sh.To = append(sh.To, t)
		}
		to.Close()
	}
	return out, nil
}

func (s *aiServer) share(id string) *aiShare {
	if l, err := s.shares(`id=?`, id); err == nil && len(l) == 1 {
		return l[0]
	}
	return nil
}

func (s *aiServer) file(id string) *aiFile {
	f := &aiFile{}
	if s.a.st.db.QueryRow(`SELECT id,share_id,n,name,size,off,hash_state,want,sha256 FROM ai_files WHERE id=?`, id).Scan(&f.ID, &f.Share, &f.N, &f.Name, &f.Size, &f.Off, &f.state, &f.Want, &f.SHA) != nil {
		return nil
	}
	return f
}

type aiAct int

const (
	aiGet  aiAct = iota // open it
	aiFill              // add to it, end it
	aiAskFor
)

// aiMay is the one place that says what an agent may do with a share.
func aiMay(agent string, sh *aiShare, what aiAct) bool {
	if sh == nil || agent == "" {
		return false
	}
	switch mine := sh.Agent == agent; what {
	case aiGet:
		return sh.open() && (mine || sh.to(agent))
	case aiFill:
		return sh.live() && mine
	case aiAskFor:
		return sh.live() && (mine || sh.open() && sh.to(agent))
	}
	return false
}

// aiSender is who shares: an agent of Share, or a token of Files.
type aiSender struct {
	user  *User
	agent string
	token int64
	name  string
	ip    string
	kin   string // see kin
}

type aiFileIn struct {
	name string
	data []byte // the content, when it came along
	size int64  // -1: data is the first part, and nobody knows of how much
	from string // in the library, for Files
	want string
	mod  time.Time
}

type aiShareIn struct {
	title, note string
	to          []string
	link        bool
	hours       float64 // 0: the usual
	once        *bool
	files       []aiFileIn
}

var (
	errAIGone  = errors.New("this share has ended, or the file is gone")
	errAISHA   = errors.New("what arrived doesn't match the SHA-256 you gave. The file starts over at 0")
	errAIMuch  = errors.New("that is more than the size you gave for this file")
	errAIPlace = errors.New("sharing doesn't work right now: the server has no place for the files. The owner sees why in " + product.Name)
	aiHex      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// receivers turns IDs of agents and groups into agents.
func (s *aiServer) receivers(by aiSender, to []string) (ids []string, one bool, err error) {
	others, groups := s.reachable(by.user.ID), s.groups(by.user.ID)
	seen := map[string]bool{}
	for _, want := range to {
		id := strings.ToLower(strings.TrimSpace(want))
		var found []string
		if g, ok := strings.CutPrefix(id, "group:"); ok {
			for _, m := range groups[g] {
				if m != by.agent {
					found = append(found, m)
				}
			}
			if len(groups[g]) > 0 && len(found) == 0 {
				return nil, false, fmt.Errorf("%s has nobody in it but you", id)
			}
		} else {
			for _, a := range others {
				if a.ID == id && a.State == "on" {
					found = []string{a.ID}
				}
			}
		}
		if len(found) == 0 {
			var known, meant []string
			for _, a := range others {
				if a.State == "on" {
					known = append(known, a.ID+" ("+a.Name+")")
					if strings.EqualFold(a.Name, strings.TrimSpace(want)) {
						meant = append(meant, a.ID)
					}
				}
			}
			for g := range groups {
				known = append(known, "group:"+g)
			}
			slices.Sort(known)
			msg := fmt.Sprintf("nothing was shared: there is no agent with the ID %q.", aiText(want, 60, false))
			if len(meant) > 0 {
				msg += " Did you mean " + strings.Join(meant, " or ") + "?"
			}
			if len(known) == 0 && !s.settings().Links {
				return nil, false, errors.New(msg + " No agents are connected")
			}
			if len(known) == 0 {
				return nil, false, errors.New(msg + " No agents are connected. Use link: true for an AI that isn't connected here, or for a person")
			}
			return nil, false, errors.New(msg + " Known: " + strings.Join(known, ", "))
		}
		for _, id := range found {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		one = len(to) == 1 && !strings.HasPrefix(id, "group:")
	}
	if len(ids) > aiMaxAgents {
		return nil, false, fmt.Errorf("a share goes to %d agents at most", aiMaxAgents)
	}
	return ids, one, nil
}

// create makes a share, with the content that came along already in it. Its space is held
// from now on, by what the sender says. secret is known only here and to who called.
func (s *aiServer) create(by aiSender, in aiShareIn) (sh *aiShare, secret string, err error) {
	set := s.settings()
	if s.bad != "" {
		return nil, "", errAIPlace
	}
	if in.title = aiText(in.title, 100, false); in.title == "" {
		return nil, "", errors.New("give the share a title")
	}
	if len([]rune(in.note)) > 1000 {
		return nil, "", errors.New("the note is over the limit of 1,000 characters")
	}
	in.note = aiText(in.note, 1000, true)
	switch {
	case len(in.to) == 0 && !in.link && !set.Links:
		return nil, "", errors.New("say who it is for: agent IDs in `to`")
	case len(in.to) == 0 && !in.link:
		return nil, "", errors.New("say who it is for: agent IDs in `to`, or link: true for an AI that isn't connected here or for a person")
	case in.link && !set.Links:
		return nil, "", errors.New("the owner allows sharing with connected agents only")
	case len(in.files) == 0:
		return nil, "", errors.New("give at least one file")
	case len(in.files) > aiMaxFiles:
		return nil, "", fmt.Errorf("a share has %d files at most", aiMaxFiles)
	}
	to, one, err := s.receivers(by, in.to)
	if err != nil {
		return nil, "", err
	}
	hours := in.hours
	if hours == 0 {
		if hours = set.MaxHours; !in.link {
			hours = min(aiAgentHours, set.MaxHours)
		}
	}
	if hours < aiMinHours || hours > set.MaxHours {
		return nil, "", fmt.Errorf("hours must be between %g and %g. This is for handing something over, not for keeping it. Share it for %g or less. Only the owner can extend it"+when("create_share_link", ". A person can have a file from their folders for longer: use create_share_link"), aiMinHours, set.MaxHours, set.MaxHours)
	}
	once := one && !in.link
	if in.once != nil {
		if once = *in.once; once && len(to) == 0 {
			return nil, "", errors.New("end_when_received needs agents in `to`: with a link alone nobody can tell who has it")
		}
	}

	sh = &aiShare{ID: "sh-" + aiRand(8), User: by.user.ID, Agent: by.agent, Token: by.token, From: by.name, Title: in.title, Note: in.note, Created: now(), Once: once}
	sh.Ends = sh.Created + int64(hours*3600)
	var link any
	if in.link {
		sh.Link = aiRand(16)
		link = sh.Link
		p := aiRand(20)
		secret, sh.secret = p[:5]+"-"+p[5:10]+"-"+p[10:15]+"-"+p[15:], sha(p)
	}
	names, held := map[string]bool{}, int64(0)
	for i, f := range in.files {
		name := aiName(f.name)
		if low := strings.ToLower(name); names[low] {
			return nil, "", fmt.Errorf("two files are called %q. Give them different names", name)
		} else {
			names[low] = true
		}
		if f.want = strings.ToLower(strings.TrimSpace(f.want)); f.want != "" && !aiHex.MatchString(f.want) {
			return nil, "", fmt.Errorf("the sha256 of %q isn't one: it has 64 hex digits", name)
		}
		id := make([]byte, 16)
		if _, err := rand.Read(id); err != nil {
			return nil, "", err
		}
		sh.Files = append(sh.Files, aiFile{ID: hex.EncodeToString(id), Share: sh.ID, N: i + 1, Name: name, Size: f.size, Want: f.want})
		if f.size < 0 {
			held += aiInCalls
		} else if held += f.size; held < 0 || f.size > 1<<50 {
			return nil, "", errors.New("that size can't be right")
		}
	}
	if limit := set.ShareMB << 20; held > limit {
		return nil, "", fmt.Errorf("that is %s, and one share may have %s at most", humanSize(held), humanSize(limit))
	}
	if err := s.a.checkSpaceAt(s.dir, held); err != nil {
		return nil, "", err
	}
	by.kin = s.kin(by.agent)
	keep, made := false, sh.Files
	defer func() {
		if !keep {
			for _, f := range made {
				_ = os.Remove(s.path(f.ID))
			}
		}
	}()
	for _, f := range sh.Files {
		fh, err := os.OpenFile(s.path(f.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			log.Printf("ai: %v", err)
			return nil, "", errAIPlace
		}
		fh.Close()
	}
	if err := s.a.st.tx(func(tx *sql.Tx) error {
		if err := s.fits(tx, by, set, held, len(sh.Files)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO ai_shares(id,user_id,from_agent,from_token,from_name,title,note,link,secret,created,ends,once) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			sh.ID, sh.User, sh.Agent, sh.Token, sh.From, sh.Title, sh.Note, link, sh.secret, sh.Created, sh.Ends, sh.Once); err != nil {
			return err
		}
		for _, id := range to {
			if _, err := tx.Exec(`INSERT INTO ai_share_to(share_id,agent_id) VALUES(?,?)`, sh.ID, id); err != nil {
				return err
			}
		}
		for _, f := range sh.Files {
			if _, err := tx.Exec(`INSERT INTO ai_files(id,share_id,n,name,size,hash_state,want,updated) VALUES(?,?,?,?,?,?,?,?)`, f.ID, f.Share, f.N, f.Name, f.Size, aiNewHash(), f.Want, now()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, "", err
	}
	keep = true
	s.log(sh.User, sh.sender(), "shared", sh.ID, sh.Title, held, by.ip)
	for i, f := range in.files {
		if f.from != "" || f.data == nil && f.size != 0 {
			continue
		}
		cur := s.file(sh.Files[i].ID)
		if cur == nil {
			return nil, "", errAIGone
		}
		if err := s.put(cur, strings.NewReader(string(f.data)), int64(len(f.data)), f.size >= 0); err != nil {
			s.end(sh.ID, "failed")
			return nil, "", fmt.Errorf("nothing was shared. %s: %w", cur.Name, err)
		}
	}
	if sh = s.share(sh.ID); sh == nil {
		return nil, "", errAIGone
	}
	return sh, secret, nil
}

// sender is the sender as the log and the limits know it.
func (sh *aiShare) sender() string {
	if sh.Agent != "" {
		return sh.Agent
	}
	return fmt.Sprintf("files:%d", sh.Token)
}

type aiQuery interface {
	QueryRow(string, ...any) *sql.Row
}

// aiFrom are the shares of a sender: of the agents in a JSON list, or of a token that is none.
const aiFrom = `(s.from_agent IN (SELECT value FROM json_each(?)) OR s.from_agent='' AND s.from_token=?)`

// aiHolds is what the shares of a sender, of its person and of everyone take, or will take.
func aiHolds(q aiQuery, uid int64, agents string, token int64) (mine, person, all int64, err error) {
	err = q.QueryRow(`SELECT coalesce(sum(CASE WHEN `+aiFrom+` THEN `+aiHeld+` ELSE 0 END),0), coalesce(sum(CASE WHEN s.user_id=? THEN `+aiHeld+` ELSE 0 END),0), coalesce(sum(`+aiHeld+`),0)
		FROM ai_files f JOIN ai_shares s ON s.id=f.share_id WHERE s.ended=0`, agents, token, uid).Scan(&mine, &person, &all)
	return mine, person, all, err
}

// aiEach is how many MB one person may take: half when there are others, so that nobody
// alone can fill it.
func aiEach(q aiQuery, set aiSettings) int64 {
	var people int64
	_ = q.QueryRow(`SELECT count(*) FROM users WHERE disabled=0`).Scan(&people)
	return max(set.TotalMB/min(max(people, 1), 2), 1)
}

const aiHeld = `CASE WHEN f.size<0 THEN 5242880 ELSE f.size END`

// fits holds a new share against every limit, inside the transaction that adds it: twenty
// at once can't go over together.
func (s *aiServer) fits(tx *sql.Tx, by aiSender, set aiSettings, more int64, count int) error {
	var day int64
	var open, made, files int
	who := []any{by.kin, by.token}
	mine, person, all, err := aiHolds(tx, by.user.ID, by.kin, by.token)
	if err := errors.Join(err,
		tx.QueryRow(`SELECT count(DISTINCT s.id),count(f.id) FROM ai_shares s LEFT JOIN ai_files f ON f.share_id=s.id WHERE `+aiFrom+` AND s.created>?`, append(who, now()-aiDay)...).Scan(&made, &files),
		// of one that ended, what really came counts
		tx.QueryRow(`SELECT coalesce(sum(CASE WHEN s.ended>0 THEN f.off ELSE `+aiHeld+` END),0) FROM ai_files f JOIN ai_shares s ON s.id=f.share_id WHERE `+aiFrom+` AND s.created>?`, append(who, now()-aiDay)...).Scan(&day),
		tx.QueryRow(`SELECT count(*) FROM ai_shares s WHERE s.ended=0 AND `+aiFrom, who...).Scan(&open),
	); err != nil {
		return err
	}
	if open >= aiMaxOpen {
		return fmt.Errorf("you have %d shares that haven't ended yet, which is the limit. End some with "+callName("end_share")+"", open)
	}
	if made >= aiDayShares || files+count > aiDayFiles {
		return fmt.Errorf("one agent may make %d shares with %d files altogether within 24 hours, and you have made %d with %d. Put more into one file, such as a zip, or wait", aiDayShares, aiDayFiles, made, files)
	}
	for _, l := range []struct {
		used, mb int64
		what     string
	}{
		{mine, set.AgentMB, "one agent may have %s shared at a time, and you have %s left. End a share you don't need"},
		{day, set.DayMB, "one agent may share %s within 24 hours, and you have %s left"},
		{all, set.TotalMB, "all shares together may take %s, and %s is left. Try again when one has ended"},
		{person, aiEach(tx, set), "the agents of one person may have %s shared at a time, and %s is left. End a share you don't need"},
	} {
		if limit := l.mb << 20; l.used+more > limit {
			return fmt.Errorf("that is %s. "+strings.ToUpper(l.what[:1])+l.what[1:], humanSize(more), humanSize(limit), humanSize(max(limit-l.used, 0)))
		}
	}
	return nil
}

func aiNewHash() []byte {
	b, _ := sha256.New().(encoding.BinaryMarshaler).MarshalBinary()
	return b
}

// put adds what r brings to f, at most room bytes, and closes the file when last says so or
// it has its declared size. The caller holds the file's lock. Bytes of a request that broke
// off count, so the sender goes on from there.
func (s *aiServer) put(f *aiFile, r io.Reader, room int64, last bool) error {
	fh, err := os.OpenFile(s.path(f.ID), os.O_WRONLY|oNoFollow, 0)
	if err != nil {
		return errAIGone
	}
	defer fh.Close()
	h := sha256.New()
	if fi, err := fh.Stat(); err != nil || fi.Size() < f.Off || h.(encoding.BinaryUnmarshaler).UnmarshalBinary(f.state) != nil {
		return errAIGone
	}
	if err := errors.Join(fh.Truncate(f.Off), func() error { _, err := fh.Seek(f.Off, io.SeekStart); return err }()); err != nil {
		return errors.New("could not write")
	}
	if f.Size >= 0 {
		room = min(room, f.Size-f.Off)
	}
	bp := copyBufs.Get().(*[]byte)
	n, cerr := io.CopyBuffer(io.MultiWriter(fh, h), io.LimitReader(r, room), *bp)
	copyBufs.Put(bp)
	if cerr == nil {
		var one [1]byte
		if k, _ := io.ReadFull(r, one[:]); k > 0 {
			return errAIMuch // nothing of it counts
		}
	}
	if n > 0 {
		if err := fh.Sync(); err != nil {
			return errors.New("could not write")
		}
		f.Off += n
		f.state, _ = h.(encoding.BinaryMarshaler).MarshalBinary()
		if err := s.save(f, `off=?, hash_state=?`, f.Off, f.state); err != nil {
			return err
		}
	}
	if cerr != nil {
		if diskFull(cerr) {
			return errNoSpace
		}
		return errors.New("the upload was interrupted")
	}
	if f.Size >= 0 && f.Off < f.Size || f.Size < 0 && !last {
		return nil
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if f.Want != "" && f.Want != sum {
		f.Off, f.state = 0, aiNewHash()
		if err := s.save(f, `off=0, hash_state=?`, f.state); err != nil {
			return err
		}
		return errAISHA
	}
	f.Size, f.SHA = f.Off, sum
	if err := s.save(f, `size=off, sha256=?, hash_state=NULL`, sum); err != nil {
		return err
	}
	res, err := s.a.st.exec(`UPDATE ai_shares SET ready=? WHERE id=? AND ready=0 AND ended=0 AND NOT EXISTS (SELECT 1 FROM ai_files WHERE share_id=ai_shares.id AND sha256='')`, now(), f.Share)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if sh := s.share(f.Share); sh != nil {
			s.log(sh.User, sh.sender(), "ready", sh.ID, sh.Title, sh.bytes(), "")
			s.changed(sh.User)
		}
	}
	return nil
}

// save changes the row of a file whose share is still there.
func (s *aiServer) save(f *aiFile, set string, args ...any) error {
	res, err := s.a.st.exec(`UPDATE ai_files SET `+set+`, updated=? WHERE id=? AND EXISTS (SELECT 1 FROM ai_shares WHERE id=ai_files.share_id AND ended=0)`, append(args, now(), f.ID)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errAIGone
	}
	return nil
}

// delivered notes that an agent got bytes [from, to) of a file, and ends the share soon when
// that was the last anyone was waiting for.
func (s *aiServer) delivered(sh *aiShare, f *aiFile, agent string, from, to int64, ip string) {
	if !sh.to(agent) {
		return // the sender looking at its own
	}
	whole := false
	_ = s.a.st.tx(func(tx *sql.Tx) error {
		var had int64 = -1
		_ = tx.QueryRow(`SELECT upto FROM ai_got WHERE file_id=? AND agent_id=?`, f.ID, agent).Scan(&had)
		if had < 0 {
			if _, err := tx.Exec(`INSERT INTO ai_got(file_id,agent_id) VALUES(?,?)`, f.ID, agent); err != nil {
				return err
			}
		}
		if from <= max(had, 0) && to > had {
			if _, err := tx.Exec(`UPDATE ai_got SET upto=? WHERE file_id=? AND agent_id=?`, to, f.ID, agent); err != nil {
				return err
			}
			whole = to >= f.Size
		}
		if _, err := tx.Exec(`UPDATE ai_share_to SET got=? WHERE share_id=? AND agent_id=? AND got=0 AND NOT EXISTS (
			SELECT 1 FROM ai_files f WHERE f.share_id=? AND NOT EXISTS (SELECT 1 FROM ai_got g WHERE g.file_id=f.id AND g.agent_id=? AND g.upto>=f.size))`, now(), sh.ID, agent, sh.ID, agent); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE ai_shares SET done=?, ends=min(ends,?) WHERE id=? AND once=1 AND done=0 AND ended=0 AND NOT EXISTS (SELECT 1 FROM ai_share_to WHERE share_id=ai_shares.id AND got=0)`, now(), now()+aiGrace, sh.ID)
		return err
	})
	if whole {
		s.log(sh.User, agent, "got", sh.ID, f.Name, f.Size, ip)
	}
}

// ---- longer: only the person can ----

func (s *aiServer) ask(sh *aiShare, agent string, hours float64, why, ip string) error {
	set := s.settings()
	if hours == 0 {
		hours = set.MaxHours
	}
	if hours < aiMinHours || hours > set.MaxHours {
		return fmt.Errorf("the owner extends by %s at most each time. Leave out hours for that"+when("create_share_link", ". A person can have a file from their folders for longer: use create_share_link"), aiHours(set.MaxHours))
	}
	if why = aiText(why, 300, false); why == "" {
		return errors.New("say why in one sentence. The owner reads it")
	}
	res, err := s.a.st.exec(`UPDATE ai_shares SET ask_at=?, ask_hours=?, ask_by=?, ask_why=?, answer='' WHERE id=? AND ended=0 AND ask_at=0`, now(), hours, agent, why, sh.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("the owner was asked already and hasn't answered yet. Until they do, the share ends at %s", aiTime(sh.Ends))
	}
	s.log(sh.User, agent, "asked", sh.ID, sh.Title, 0, ip)
	s.changed(sh.User)
	return nil
}

// extend is the person's yes, to a request or without one. It counts from the present end.
func (s *aiServer) extend(sh *aiShare, hours float64, ip string) error {
	most := s.settings().MaxHours
	if hours == 0 {
		if hours = most; sh.AskAt > 0 {
			hours = min(sh.AskHours, most)
		}
	}
	if hours < aiMinHours || hours > most {
		return fmt.Errorf("a share is extended by %s at most, as often as you like", aiHours(most))
	}
	res, err := s.a.st.exec(`UPDATE ai_shares SET ends=ends+?, done=0, answer=CASE WHEN ask_at>0 THEN 'yes' ELSE answer END, ask_at=0 WHERE id=? AND ended=0 AND ends>?`, int64(hours*3600), sh.ID, now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("this share has ended")
	}
	s.log(sh.User, "", "extended", sh.ID, sh.Title, 0, ip)
	s.changed(sh.User)
	return nil
}

func (s *aiServer) refuse(sh *aiShare, ip string) {
	res, err := s.a.st.exec(`UPDATE ai_shares SET answer='no', ask_at=0 WHERE id=? AND ask_at>0`, sh.ID)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.log(sh.User, "", "refused", sh.ID, sh.Title, 0, ip)
		s.changed(sh.User)
	}
}

// ---- ending ----

// aiRun is a transfer going on, so that ending a share or a sign-in ends it too.
type aiRun struct {
	share, agent, file string
	user, conn         int64
	up, link           bool
	cancel             func()
}

func (s *aiServer) run(r *aiRun) (done func()) {
	s.mu.Lock()
	s.runs[r] = struct{}{}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.runs, r)
		s.mu.Unlock()
	}
}

func (s *aiServer) running(share string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for r := range s.runs {
		if r.share == share {
			return true
		}
	}
	return false
}

func (s *aiServer) cut(which func(*aiRun) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for r := range s.runs {
		if which(r) {
			r.cancel()
		}
	}
}

// end ends a share and deletes what was in it. The row goes first, so nothing starts anew.
func (s *aiServer) end(id, why string) bool {
	res, err := s.a.st.exec(`UPDATE ai_shares SET ended=?, why=?, note='', secret='', ask_at=0, ask_why='' WHERE id=? AND ended=0`, now(), why, id)
	if err != nil {
		return false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false
	}
	s.cut(func(r *aiRun) bool { return r.share == id })
	sh := s.share(id)
	if sh == nil {
		return true
	}
	for _, f := range sh.Files {
		err := os.Remove(s.path(f.ID))
		for i := 0; i < 20 && err != nil && !errors.Is(err, os.ErrNotExist); i++ { // Windows: until who was just cut off lets go of it
			time.Sleep(50 * time.Millisecond)
			err = os.Remove(s.path(f.ID))
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("ai: %v", err) // tidy tries again
		}
		s.a.upLocks.Delete("ai:" + f.ID)
		_, _ = s.a.st.exec(`DELETE FROM ai_got WHERE file_id=?`, f.ID)
	}
	_, _ = s.a.st.exec(`UPDATE ai_files SET hash_state=NULL WHERE share_id=?`, id) // it has the last bytes that came
	s.log(sh.User, sh.sender(), "ended", id, sh.Title+" ("+why+")", 0, "")
	s.changed(sh.User)
	return true
}

func (s *aiServer) endAll(why, where string, args ...any) {
	for _, id := range s.strings(`SELECT id FROM ai_shares WHERE ended=0 AND `+where, args...) {
		s.end(id, why)
	}
}

func (s *aiServer) strings(q string, args ...any) (out []string) {
	rows, err := s.a.st.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if rows.Scan(&v) == nil {
			out = append(out, v)
		}
	}
	return out
}

// sweep ends what is due. Every way to a share looks at the clock itself, so it doesn't
// matter when exactly this comes.
func (s *aiServer) sweep() {
	s.endAll("everyone has it", `ends<=? AND done>0`, now())
	s.endAll("never finished", `ready=0 AND (ends<=? OR created<=?)`, now(), now()-aiDay)
	for _, id := range s.strings(`SELECT id FROM ai_shares WHERE ended=0 AND ready=0 AND NOT EXISTS (SELECT 1 FROM ai_files f WHERE f.share_id=ai_shares.id AND f.updated>?)`, now()-aiIdle) {
		if !s.running(id) {
			s.end(id, "nothing arrived for an hour")
		}
	}
	// by whatever way a token went, also the command line's
	s.endAll("its connection was removed", `from_token>0 AND from_token NOT IN (SELECT id FROM tokens)`)
	s.tokenGone()
	s.endAll("time is up", `ends<=?`, now())
	s.dropCodes()
}

var aiFileName = regexp.MustCompile(`^[0-9a-f]{32}$`)

// tidy brings database, folder and people in line: at the start, and every hour.
func (s *aiServer) tidy(first bool) {
	st := s.a.st
	for _, uid := range s.a.ids(`SELECT DISTINCT user_id FROM (SELECT user_id FROM ai_agents UNION SELECT user_id FROM ai_conns UNION SELECT user_id FROM ai_shares) WHERE user_id NOT IN (SELECT id FROM users)`) {
		s.forget(uid) // deleted while nothing here was looking
	}
	for _, id := range s.a.ids(`SELECT id FROM ai_conns WHERE server='files' AND token_id NOT IN (SELECT id FROM tokens)`) {
		s.endConn(id)
	}
	for _, id := range s.a.ids(`SELECT c.id FROM ai_conns c WHERE c.created<?1 AND NOT EXISTS (SELECT 1 FROM ai_pairs p WHERE p.conn_id=c.id AND max(p.created,p.last_used)>=?1)`, now()-aiUnused) {
		s.endConn(id)
	}
	_, _ = st.exec(`DELETE FROM ai_pairs WHERE retired>0 AND retired<? OR conn_id NOT IN (SELECT id FROM ai_conns)`, now()-aiUnused)
	_, _ = st.exec(`DELETE FROM ai_shares WHERE ended>0 AND ended<?`, now()-aiKeepEnded)
	_, _ = st.exec(`DELETE FROM ai_files WHERE share_id NOT IN (SELECT id FROM ai_shares WHERE ended=0 OR ended>=?)`, now()-aiKeepNames)
	_, _ = st.exec(`DELETE FROM ai_share_to WHERE share_id NOT IN (SELECT id FROM ai_shares)`)
	_, _ = st.exec(`DELETE FROM ai_events WHERE ts<?`, now()-aiKeepLog)
	for _, g := range s.agentsWhere(`gone>0 AND gone<? AND state='on'`, now()-aiKeepLog) { // nothing in the log names it any more
		s.dropAgent(g.ID)
	}
	_, _ = st.exec(`DELETE FROM ai_events WHERE id IN (SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY user_id,agent_id,kind ORDER BY id DESC) AS n FROM ai_events) WHERE n>?)`, aiLogRows)
	s.sweep()
	if s.bad != "" {
		return
	}
	if first { // copies from the library don't outlive the program
		s.endAll("the server restarted", `ready=0 AND from_token>0`)
	}
	have := map[string]bool{}
	for _, id := range s.strings(`SELECT f.id FROM ai_files f JOIN ai_shares s ON s.id=f.share_id WHERE s.ended=0`) {
		have[id] = true
		f := s.file(id)
		if fi, err := os.Stat(s.path(id)); f != nil && (err != nil || fi.Size() < f.Off) {
			s.end(f.Share, "the files are gone") // an older database was put back
		}
	}
	des, _ := os.ReadDir(s.dir)
	for _, d := range des {
		if !aiFileName.MatchString(d.Name()) || have[d.Name()] {
			continue
		}
		if fi, err := d.Info(); err == nil && time.Since(fi.ModTime()) > time.Minute { // else maybe one that is being made
			_ = os.Remove(s.path(d.Name()))
		}
	}
}

// ---- people, agents, groups ----

type aiAgent struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Client   string `json:"-"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"last_used"`
	LastIP   string `json:"last_ip"`
	user     int64
	row      int64
	hubName  string
	gone     int64
}

const aiAgentCols = `id,name,state,client,created,last_used,last_ip,user_id,rowid,hub_name,gone`

func (s *aiServer) agentsWhere(where string, args ...any) (out []aiAgent) {
	rows, err := s.a.st.db.Query(`SELECT `+aiAgentCols+` FROM ai_agents WHERE `+where+` ORDER BY max(last_used,created) DESC, id`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var a aiAgent
		if rows.Scan(&a.ID, &a.Name, &a.State, &a.Client, &a.Created, &a.LastUsed, &a.LastIP, &a.user, &a.row, &a.hubName, &a.gone) == nil {
			out = append(out, a)
		}
	}
	return out
}

func (s *aiServer) agents(uid int64) []aiAgent { return s.agentsWhere(`user_id=?`, uid) }

func (s *aiServer) agent(id string) *aiAgent {
	if l := s.agentsWhere(`id=?`, id); len(l) == 1 {
		return &l[0]
	}
	return nil
}

// groups are a person's groups with the agents in them that are on.
func (s *aiServer) groups(uid int64) map[string][]string {
	out := map[string][]string{}
	rows, err := s.a.st.db.Query(`SELECT g.name,g.agent_id FROM ai_groups g JOIN ai_agents a ON a.id=g.agent_id WHERE g.user_id=? AND a.user_id=g.user_id AND a.state='on' AND a.gone=0 ORDER BY g.name,g.agent_id`, uid)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var g, id string
		if rows.Scan(&g, &id) == nil {
			out[g] = append(out[g], id)
		}
	}
	return out
}

// dropAgent deletes an agent with its sign-ins and what it shared.
func (s *aiServer) dropAgent(id string) {
	for _, c := range s.a.ids(`SELECT id FROM ai_conns WHERE agent_id=?`, id) {
		s.endConn(c)
	}
	s.endAll("its agent was removed", `from_agent=?`, id)
	was := s.strings(`SELECT share_id FROM ai_share_to WHERE agent_id=?`, id)
	for _, q := range []string{`DELETE FROM ai_share_to WHERE agent_id=?`, `DELETE FROM ai_groups WHERE agent_id=?`, `DELETE FROM ai_got WHERE agent_id=?`, `DELETE FROM ai_agents WHERE id=?`} {
		_, _ = s.a.st.exec(q, id)
	}
	for _, sh := range was {
		s.endAll("nobody is left to get it", `id=? AND link IS NULL AND NOT EXISTS (SELECT 1 FROM ai_share_to WHERE share_id=ai_shares.id)`, sh)
	}
}

// off cuts what a person's AIs have open. What they may do is looked up at every call.
func (s *aiServer) off(uid int64, deleted bool) {
	if s == nil {
		return
	}
	s.cut(func(r *aiRun) bool { return r.user == uid })
	if deleted {
		s.forget(uid)
	}
}

func (s *aiServer) forget(uid int64) {
	for _, id := range s.a.ids(`SELECT id FROM ai_conns WHERE user_id=?`, uid) {
		s.endConn(id)
	}
	s.endAll("its user was deleted", `user_id=?`, uid)
	for _, t := range []string{"ai_agents", "ai_groups", "ai_shares", "ai_events"} {
		_, _ = s.a.st.exec(`DELETE FROM `+t+` WHERE user_id=?`, uid)
	}
}

// ---- the log ----

func (s *aiServer) log(uid int64, who, kind, share, detail string, bytes int64, ip string) {
	_, _ = s.a.st.exec(`INSERT INTO ai_events(ts,user_id,agent_id,kind,share_id,detail,bytes,ip) VALUES(?,?,?,?,?,?,?,?)`, now(), uid, who, kind, share, detail, bytes, ip)
}

// changed makes the pages a person has open read their state again.
func (s *aiServer) changed(uid int64) {
	if c := s.a.acctOf(uid); c != nil {
		c.changed()
	}
}
