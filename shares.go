package main

import (
	"archive/zip"
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"burrow/internal/receive"

	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/crypto/bcrypt"
)

type Share struct {
	ID         string   `json:"id"`
	Path       string   `json:"path"`
	IsDir      bool     `json:"dir"`
	Mode       string   `json:"mode"` // link | drop | collection | receive
	Label      string   `json:"label"`
	Note       string   `json:"note"`
	Created    int64    `json:"created"`
	Expires    int64    `json:"expires"`
	HasPW      bool     `json:"has_password"`
	MaxDL      int64    `json:"max_downloads"`
	DL         int64    `json:"downloads"`
	Revoked    bool     `json:"revoked"`
	LastAccess int64    `json:"last_access"`
	AllowUp    bool     `json:"allow_upload"`      // collection: recipients may add files
	InLibrary  bool     `json:"-"`                 // where files go is a folder of the library, not one below /drop
	Tailnet    bool     `json:"tailnet,omitempty"` // it opens only in the owner's Tailscale network
	Outside    bool     `json:"outside,omitempty"` // the opposite, said only where the app is shown
	Sort       string   `json:"sort,omitempty"`    // of a link that takes files: "", sender or day
	Quick      bool     `json:"quick"`             // made from the phone's share menu; see quick.go
	Items      int      `json:"items,omitempty"`
	State      string   `json:"state"` // active | expired | revoked | used-up | missing | unavailable
	URL        string   `json:"url"`
	OwnerID    int64    `json:"owner_id"`
	Owner      string   `json:"owner,omitempty"`   // filled in for admins, who see everyone's links
	Limited    bool     `json:"limited,omitempty"` // only for People, see sharepeople.go
	People     []string `json:"people,omitempty"`
	// a link to something on another device, see carry.go
	Device    string `json:"on_device,omitempty"`  // its id in the owner's account; Path is there
	Keep      bool   `json:"keep,omitempty"`       // with a copy here
	Pushed    bool   `json:"pushed,omitempty"`     // which that device sends by itself
	Copy      string `json:"copy,omitempty"`       // copying | waiting | failed, "" once it is whole
	CopyError string `json:"copy_error,omitempty"` //
	Waiting   bool   `json:"waiting,omitempty"`    // it opens when the device is back
	whole     bool
	gone      bool // what the device said last

	pwHash  string
	maxDrop int64 // a file drop's limit for all of it
	receiveStats
}

// A share is only a database row: it points at library paths and never copies files.
const shareCols = `s.id,s.path,s.is_dir,s.mode,s.label,s.note,s.created,s.expires,s.pw_hash,s.max_dl,s.dl,s.revoked,s.last_access,s.allow_upload,s.owner_id,s.quick,s.in_library,s.sort,s.max_bytes,s.keep,s.gone,s.pushed`

func scanShare(sc interface{ Scan(...any) error }, extra ...any) (Share, error) {
	var s Share
	keep := 0
	err := sc.Scan(append([]any{&s.ID, &s.Path, &s.IsDir, &s.Mode, &s.Label, &s.Note, &s.Created, &s.Expires, &s.pwHash, &s.MaxDL, &s.DL, &s.Revoked, &s.LastAccess, &s.AllowUp, &s.OwnerID, &s.Quick, &s.InLibrary, &s.Sort, &s.maxDrop, &keep, &s.gone, &s.Pushed}, extra...)...)
	s.Device, s.Path = farOf(s.Path)
	s.Keep, s.whole = keep > 0, keep == 2
	s.pwHash, s.Limited = strings.CutPrefix(s.pwHash, peopleMark)
	s.HasPW = s.pwHash != ""
	if s.Mode == "drop" {
		s.MaxBytes = s.maxDrop
	} else if s.Mode != "collection" {
		s.InLibrary = true
	}
	return s, err
}

// shareOwner returns the link's owner if the account still exists and is enabled.
// Links run with their owner's permissions, never more.
func (a *App) shareOwner(s Share) *User { return a.activeUser(s.OwnerID) }

func (a *App) shareState(s *Share) string { return a.shareStateFor(s, a.shareOwner(*s)) }

// shareStateFor works out whether a link still works. A link stops working when its
// owner is gone or disabled, or can no longer share what it points at; a file drop
// needs its owner to still be an admin, since drops write outside every folder grant.
func (a *App) shareStateFor(s *Share, owner *User) string {
	// checked first: nothing below (download resume included) may run without an owner
	if owner == nil {
		return "unavailable"
	}
	switch {
	case s.Revoked:
		return "revoked"
	case s.Expires > 0 && s.Expires <= now():
		return "expired"
	case s.MaxDL > 0 && s.DL >= s.MaxDL:
		return "used-up"
	}
	if s.Device != "" {
		if c := a.acctOf(owner.ID); s.Mode != "link" || !a.carries() || c == nil {
			return "unavailable"
		} else if rs, _, ok := c.ready(); !ok || !rs.Has(s.Device) { // a removed device's links end
			return "unavailable"
		}
		return "active"
	}
	if s.Mode == "link" || s.Mode == "receive" || s.Mode == "drop" && s.InLibrary {
		if _, _, err := a.resolve(s.Path); err != nil {
			return "missing"
		}
	}
	switch {
	case s.Mode == "link" && !owner.can(s.Path, permShare):
		return "unavailable"
	case (s.Mode == "receive" || s.Mode == "drop" && s.InLibrary) && !canReceive(owner, s.Path):
		return "unavailable"
	case s.Mode == "drop" && !s.InLibrary && !owner.Admin:
		return "unavailable"
	}
	return "active"
}

func (a *App) baseURL(r *http.Request) string {
	if u := strings.TrimRight(a.st.get("public_url"), "/"); u != "" {
		return u
	}
	if a.host.on() {
		return a.host.url
	}
	if h := a.acct.shareHost(); h != "" {
		return "https://" + h
	}
	scheme := "http"
	if a.isHTTPS(r) {
		scheme = "https"
	}
	host := r.Host
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	if xf := r.Header.Get("X-Forwarded-Host"); xf != "" && a.trusted(peer) && !strings.ContainsAny(xf, "/\\@ ") {
		host = xf
	}
	if host == "burrow" && a.acct != nil { // asked by another device through the Connect server, which leaves no address to use
		if l := a.acct.lanAddrs(); len(l) > 0 {
			return l[0]
		}
		return "http://127.0.0.1" // the apps say that it opens nowhere else
	}
	return scheme + "://" + host
}

// address fills in the link as its owner hands it out.
func (a *App) address(r *http.Request, s *Share) {
	s.Outside = a.hosted != nil && s.Mode == "drop" && !s.InLibrary
	if s.Mode == "receive" {
		a.fillReceive(s, a.baseURL(r))
		return
	}
	s.URL = a.linkURL(r, s.ID)
	s.Tailnet = a.tail.only(s.URL)
}

func (a *App) getShare(id string) (Share, error) {
	return scanShare(a.st.db.QueryRow(`SELECT `+shareCols+` FROM shares s WHERE s.id=?`, id))
}

// ownedShare loads a share u may manage: their own, or any share for an admin, and
// through a folder-limited token only links inside its folders. Anyone else gets
// "not found", so share ids can't be probed.
func (a *App) ownedShare(u *User, id string) (Share, error) {
	s, err := a.getShare(id)
	if err != nil {
		return s, err
	}
	if (!u.Admin && s.OwnerID != u.ID) || !a.shareInScope(u, s) {
		return Share{}, sql.ErrNoRows
	}
	return s, nil
}

// listShares lists u's links (every link for an admin), optionally only those for one path.
func (a *App) listShares(r *http.Request, u *User, pathFilter string, activeOnly bool) ([]Share, error) {
	return a.sharesOf(r, u, pathFilter, activeOnly, `s.mode<>'receive'`) // codes have a list of their own, /api/receives
}

func (a *App) sharesOf(r *http.Request, u *User, pathFilter string, activeOnly bool, which string) ([]Share, error) {
	q := `SELECT ` + shareCols + `, coalesce(o.username,'') FROM shares s LEFT JOIN users o ON o.id=s.owner_id WHERE ` + which
	var args []any
	if !u.Admin {
		q += ` AND s.owner_id=?`
		args = append(args, u.ID)
	}
	if pathFilter != "" {
		q += ` AND ((s.mode='link' AND s.path=?) OR (s.mode='collection' AND s.id IN (SELECT share_id FROM share_items WHERE path=?)))`
		args = append(args, cleanRel(pathFilter), cleanRel(pathFilter))
	}
	q += ` ORDER BY s.created DESC LIMIT 2000`
	rows, err := a.st.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	var list []Share
	for rows.Next() {
		var owner string
		s, err := scanShare(rows, &owner)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if u.Admin {
			s.Owner = owner
			if owner == "" {
				s.Owner = "(deleted user)"
			}
		}
		list = append(list, s)
	}
	rows.Close()
	out := []Share{}
	owners := map[int64]*User{}
	base := a.baseURL(r)
	for _, s := range list {
		o, ok := owners[s.OwnerID]
		if !ok {
			o = a.shareOwner(s)
			owners[s.OwnerID] = o
		}
		s.State = a.shareStateFor(&s, o)
		a.fillFar(&s)
		if (activeOnly && s.State != "active") || !a.shareInScope(u, s) {
			continue
		}
		s.URL, s.Outside = a.linkOn(base, s.ID), a.hosted != nil && s.Mode == "drop" && !s.InLibrary
		if s.Mode == "receive" {
			a.fillReceive(&s, base)
		}
		s.Tailnet = a.tail.only(s.URL)
		if s.Limited {
			s.People = a.people(s.ID)
		}
		if s.Mode == "collection" {
			_ = a.st.db.QueryRow(`SELECT count(*) FROM share_items WHERE share_id=?`, s.ID).Scan(&s.Items)
		}
		out = append(out, s)
	}
	return out, nil
}

type ShareInput struct {
	Path         string   `json:"path"`
	Mode         string   `json:"mode"`
	Label        string   `json:"label"`
	Note         string   `json:"note"`
	ExpiresHours float64  `json:"expires_hours"` // 0 = use default, -1 = never
	ExpiresAt    int64    `json:"expires_at"`    // unix; wins over expires_hours
	Password     string   `json:"password"`
	MaxDownloads int64    `json:"max_downloads"`
	Slug         string   `json:"slug"`
	AllowUpload  bool     `json:"allow_upload"`
	MaxBytes     int64    `json:"max_bytes"`   // receive
	Sort         string   `json:"sort"`        // receive, drop: folders by sender or by day
	Items        []string `json:"items"`       // collection: library paths to include
	Quick        bool     `json:"quick"`       // a temporary shared folder for files sent from the phone
	People       []string `json:"people"`      // email addresses; left out, whoever has the link can open it
	MailPeople   bool     `json:"mail_people"` // send them the link

	Device string `json:"device"` // link: Path is on this other device of the account
	Keep   bool   `json:"keep"`   // and a copy of it is wanted here
	Push   bool   `json:"push"`   // which that device, a phone, sends by itself
	Dir    bool   `json:"dir"`    // of what it sends; other devices are asked
}

var slugRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{5,63}$`)
var unsafeName = regexp.MustCompile(`[^A-Za-z0-9 ._()-]+`)

var errNoReceivePW = errors.New("a code for receiving files is its own password")

var errAdminsOnly = errors.New("only admins can do that")

// createShare makes a link owned by u. Nothing is copied and no folder is created:
// a drop's or shared folder's upload folder only appears when the first file arrives.
var errRemoteNoLinks = errors.New("links to a connected NAS aren't available yet; move or copy the files here first")

func (a *App) createShare(r *http.Request, u *User, in ShareInput) (Share, error) {
	in.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	if in.Mode == "" {
		in.Mode = "link"
	}
	if in.Quick {
		in.Mode, in.AllowUpload, in.Items = "collection", false, nil
		if strings.TrimSpace(in.Label) == "" {
			in.Label = "Shared files"
		}
		in.ExpiresAt = quickExpiry(in.ExpiresAt, in.ExpiresHours)
	}
	if err := a.newPeople(&in); err != nil {
		return Share{}, err
	}
	if in.Device != "" {
		if err := a.newFar(r, u, &in); err != nil {
			return Share{}, err
		}
	}
	// held from choosing an upload folder name until the row exists, so two new
	// shared folders can't claim the same folder
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	var rel string
	isDir, inLibrary := false, false
	if in.Sort != "" && in.Sort != "sender" && in.Sort != "day" {
		return Share{}, errors.New("sort must be sender or day")
	}
	switch in.Mode {
	case "link":
		if in.Device != "" { // newFar has asked it
			rel, isDir = farPath(in.Device, in.Path), in.Dir
			break
		}
		if _, _, remote := a.remoteOf(in.Path); remote {
			return Share{}, errRemoteNoLinks
		}
		abs, cr, err := a.resolve(in.Path)
		if err != nil {
			return Share{}, fmt.Errorf("can't share %q: %w", in.Path, err)
		}
		if !u.can(cr, permShare) {
			return Share{}, fmt.Errorf("can't share %q: %w", in.Path, errNotAllowed)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return Share{}, err
		}
		rel, isDir = cr, info.IsDir()
	case "drop":
		if strings.TrimSpace(in.Path) != "" && (a.hosted != nil || a.cfg.App) { // into a folder of the library
			if in.Sort == "sender" {
				return Share{}, errors.New("a link with a password doesn't ask who is sending; sort by day instead")
			}
			var err error
			if rel, err = a.newReceive(u, in.Path); err != nil {
				return Share{}, err
			}
			isDir, inLibrary = true, true
			break
		}
		if !u.Admin {
			return Share{}, errAdminsOnly
		}
		name, err := a.dropFolderName(in.Label)
		if err != nil {
			return Share{}, err
		}
		rel, isDir = name, true
	case "collection":
		if strings.TrimSpace(in.Label) == "" {
			return Share{}, errors.New("give the shared folder a name")
		}
		if in.AllowUpload && !u.Admin {
			return Share{}, errors.New("only admins can let recipients upload")
		}
		for _, p := range in.Items {
			if _, err := a.shareableItem(u, p); err != nil {
				return Share{}, err
			}
		}
		isDir = true
		if in.Quick {
			break // its folder is named after the link, below
		}
		name, err := a.newUploadFolder(in.Label)
		if err != nil {
			return Share{}, err
		}
		rel = name
	case "receive":
		if in.Password != "" {
			return Share{}, errNoReceivePW
		}
		var err error
		if rel, err = a.newReceive(u, in.Path); err != nil {
			return Share{}, err
		}
		isDir = true
	default:
		return Share{}, errors.New("mode must be link, drop, collection or receive")
	}
	id := randSlug(12)
	if s := strings.TrimSpace(in.Slug); s != "" {
		if !slugRe.MatchString(s) {
			return Share{}, errors.New("custom link name: 6-64 letters, digits, - or _")
		}
		var n int
		// a copy lies in a folder with the link's name, and some disks don't tell A from a
		_ = a.st.db.QueryRow(`SELECT count(*) FROM shares WHERE id=? OR ? AND id=? COLLATE NOCASE AND substr(path,1,1)=?`, s, in.Device != "", s, farMark).Scan(&n)
		if n > 0 {
			return Share{}, errors.New("that link name is taken")
		}
		id = s
	}
	if in.Quick {
		rel = id
	}
	exp := int64(0)
	switch {
	case in.ExpiresAt > 0:
		exp = in.ExpiresAt
	case in.ExpiresHours > 0:
		exp = now() + int64(in.ExpiresHours*3600)
	case in.ExpiresHours == 0:
		if d, _ := strconv.ParseFloat(a.st.get("default_expiry_hours"), 64); d > 0 {
			exp = now() + int64(d*3600)
		}
	}
	pw := ""
	if in.Password != "" {
		h, err := bcrypt.GenerateFromPassword([]byte(in.Password), 10)
		if err != nil {
			return Share{}, err
		}
		pw = string(h)
	}
	begun, made := false, false
	defer func() {
		if begun && !made { // half a link would be open, with the name taken
			for _, q := range []string{`DELETE FROM share_items WHERE share_id=?`, `DELETE FROM receives WHERE share_id=?`, `DELETE FROM shares WHERE id=?`} {
				_, _ = a.st.exec(q, id)
			}
			a.forgetPeople(id)
		}
	}()
	if in.People != nil {
		if in.MailPeople && !a.mayMail(u, len(in.People)) {
			return Share{}, errPeople{errPeopleMails}
		}
		pw = peopleMark + pw
	}
	label := strings.TrimSpace(in.Label)
	if label == "" && (in.Mode == "link" || in.Mode == "receive" || inLibrary) {
		label = path.Base(rel)
	}
	keep := 0
	switch {
	case in.Device == "":
		in.Push = false
	case in.Push: // there is nobody to ask what is missing
		keep = 2
	case in.Keep:
		keep = 1
	}
	if in.Device != "" { // what is left of an earlier link with this name isn't this one's
		a.dropKept(Share{ID: id, OwnerID: u.ID})
	}
	err := a.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO shares(id,path,is_dir,mode,label,note,created,expires,pw_hash,max_dl,allow_upload,owner_id,quick,in_library,sort,max_bytes,keep,pushed) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, rel, isDir, in.Mode, trunc(label, 200), trunc(in.Note, 2000), now(), exp, pw, max64(in.MaxDownloads, 0), in.Mode == "collection" && in.AllowUpload, u.ID, in.Quick, inLibrary, in.Sort, max64(in.MaxBytes, 0), keep, in.Push)
		if err == nil && in.People != nil { // only now is the name this link's
			err = setPeople(tx, id, in.People)
		}
		return err
	})
	if err != nil {
		return Share{}, err
	}
	begun = true
	if in.Mode == "receive" {
		if err := a.saveReceive(id, in.MaxBytes); err != nil {
			return Share{}, err
		}
	}
	if dev := authOf(r).deviceID; dev != "" { // so the person can be told if that device is removed
		_, _ = a.st.exec(`UPDATE shares SET by_acct=coalesce((SELECT acct FROM devices WHERE id=?),'') WHERE id=?`, dev, id)
	}
	if in.Mode == "collection" {
		if err := a.addItems(u, id, in.Items, u); err != nil {
			return Share{}, err
		}
	}
	made = true
	s, err := a.getShare(id)
	s.State, s.People = a.shareState(&s), in.People
	if keep == 1 {
		go func(s Share) { _ = a.keep(s) }(s)
	}
	a.fillFar(&s)
	a.address(r, &s)
	if err == nil && in.MailPeople {
		a.mailLink(u, s, in.People)
	}
	return s, err
}

type SharePatch struct {
	Label        *string   `json:"label"`
	Note         *string   `json:"note"`
	ExpiresAt    *int64    `json:"expires_at"`
	ExpiresHours *float64  `json:"expires_hours"`
	Password     *string   `json:"password"` // "" removes it
	MaxDownloads *int64    `json:"max_downloads"`
	Revoked      *bool     `json:"revoked"`
	AllowUpload  *bool     `json:"allow_upload"`
	MaxBytes     *int64    `json:"max_bytes"`
	ResetCount   bool      `json:"reset_count"`
	Path         *string   `json:"path"` // receive, drop: what comes from now on goes to this folder of the library
	Move         bool      `json:"move"` // and what has arrived goes there too
	Sort         *string   `json:"sort"`
	People       *[]string `json:"people"` // only these can open it from now on, or nobody if it is empty
	Anyone       bool      `json:"anyone"` // whoever has the link can open it again
	Keep         *bool     `json:"keep"`   // a link to another device: a copy here, or none any more
}

// patchShare changes a link u may manage (see ownedShare).
func (a *App) patchShare(u *User, id string, p SharePatch) error {
	s, err := a.ownedShare(u, id)
	if err != nil {
		return err
	}
	if p.AllowUpload != nil && *p.AllowUpload && !u.Admin {
		return errAdminsOnly
	}
	pw := ""
	if p.Password != nil && *p.Password != "" {
		b, err := bcrypt.GenerateFromPassword([]byte(*p.Password), 10)
		if err != nil {
			return err
		}
		pw = string(b)
	}
	if p.Anyone || p.People != nil {
		list := []string{}
		if p.People != nil {
			if list, err = cleanPeople(*p.People); err != nil {
				return err
			}
		}
		switch {
		case p.Anyone && p.People != nil:
			return errPeople{errors.New("choose either anyone or a list of people")}
		case p.Anyone || s.Limited:
		case s.Mode == "receive":
			return errPeople{errNoReceivePeople}
		case len(a.linkWays()) == 0:
			return errPeople{errNoPeople}
		}
		if !p.Anyone { // that comes last, once the password and the rest are in place
			if err := a.limitShare(s, list, false); err != nil {
				return err
			}
		}
	}
	if s.Quick {
		// always ends, so its files are always cleaned up
		if p.ExpiresAt != nil || p.ExpiresHours != nil {
			var at int64
			var h float64
			if p.ExpiresAt != nil {
				at = *p.ExpiresAt
			} else {
				h = *p.ExpiresHours
			}
			e := quickExpiry(at, h)
			p.ExpiresAt, p.ExpiresHours = &e, nil
		}
		p.AllowUpload = nil
	}
	if s.Mode == "receive" {
		if p.Password != nil && *p.Password != "" {
			return errNoReceivePW
		}
		if p.MaxBytes != nil {
			if _, err := a.st.exec(`UPDATE receives SET max_bytes=? WHERE share_id=?`, max(*p.MaxBytes, 0), id); err != nil {
				return err
			}
		}
	}
	// one statement, so that a change is made whole or not at all, and whoever turns a link
	// off hears if that didn't work
	var cols []string
	var args []any
	setTo := func(expr string, v any) { cols, args = append(cols, expr), append(args, v) }
	set := func(col string, v any) { setTo(col+`=?`, v) }
	if p.Sort != nil && (*p.Sort == "day" || *p.Sort == "sender" && s.Mode == "receive" || *p.Sort == "") {
		set("sort", *p.Sort)
	}
	if s.Mode == "drop" && (p.Password != nil || p.MaxBytes != nil && *p.MaxBytes > 0) {
		a.dropReceive(s) // the code of the sending program (programLink) would get around both
	}
	if s.Mode == "drop" && p.MaxBytes != nil {
		set("max_bytes", max(*p.MaxBytes, 0))
	}
	if p.Path != nil && (s.Mode == "receive" || s.Mode == "drop") {
		if err := a.redirectShare(u, s, *p.Path, p.Move); err != nil {
			return err
		}
	}
	if s.Mode == "receive" {
		defer func() { go a.acct.announce() }() // the Connect server may have been told it ended
	}
	if p.Label != nil {
		set("label", trunc(*p.Label, 200))
	}
	if p.Note != nil {
		set("note", trunc(*p.Note, 2000))
	}
	if p.ExpiresAt != nil {
		set("expires", *p.ExpiresAt)
	} else if p.ExpiresHours != nil {
		if *p.ExpiresHours < 0 {
			set("expires", 0)
		} else if *p.ExpiresHours > 0 { // 0 isn't "now": in a new link it stands for the usual time
			set("expires", now()+int64(*p.ExpiresHours*3600))
		}
	}
	if p.Password != nil {
		setTo(`pw_hash=CASE WHEN pw_hash LIKE '`+peopleMark+`%' THEN '`+peopleMark+`' ELSE '' END||?`, pw)
	}
	if p.MaxDownloads != nil {
		set("max_dl", max64(*p.MaxDownloads, 0))
	}
	if p.Revoked != nil {
		set("revoked", *p.Revoked)
	}
	if p.AllowUpload != nil {
		set("allow_upload", *p.AllowUpload)
	}
	if p.ResetCount {
		set("dl", 0)
	}
	if len(cols) > 0 {
		if _, err = a.st.exec(`UPDATE shares SET `+strings.Join(cols, `, `)+` WHERE id=?`, append(args, id)...); err != nil {
			return err
		}
	}
	if s.Device != "" {
		a.keepAsSaid(s.ID, p.Keep)
	}
	if p.Anyone {
		return a.limitShare(s, nil, true)
	}
	return nil
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (a *App) logShare(r *http.Request, id, kind, detail string) {
	cols, args := `share_id,ts,kind,ip,ua,detail`, []any{id, now(), kind, a.clientIP(r), trunc(r.UserAgent(), 200), trunc(detail, 500)}
	if who := visitor(r); who != "" { // the column is only there where links can be for certain people
		cols, args = cols+`,who`, append(args, who)
	}
	_, _ = a.st.exec(`INSERT INTO share_events(`+cols+`) VALUES(?`+strings.Repeat(`,?`, len(args)-1)+`)`, args...)
	_, _ = a.st.exec(`UPDATE shares SET last_access=? WHERE id=?`, now(), id)
}

type ShareEvent struct {
	TS     int64  `json:"ts"`
	Kind   string `json:"kind"`
	IP     string `json:"ip"`
	UA     string `json:"ua"`
	Detail string `json:"detail"`
	Share  string `json:"share,omitempty"`
	Who    string `json:"who,omitempty"` // the address someone proved, on a link for certain people
}

// shareEvents lists link activity: one link's if id is set, otherwise all of u's links
// (every link for an admin).
func (a *App) shareEvents(u *User, id string, limit int) ([]ShareEvent, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	who := `''`
	if a.with != nil {
		who = `who`
	}
	q := `SELECT ts,kind,ip,ua,detail,share_id,` + who + ` FROM share_events WHERE 1`
	var args []any
	if id != "" {
		if _, err := a.ownedShare(u, id); err != nil {
			return nil, err
		}
		// what is older belongs to a deleted link that had the same name
		q += ` AND share_id=? AND ts>=(SELECT created FROM shares WHERE id=share_id) ORDER BY ts DESC, id DESC LIMIT ?`
		args = append(args, id)
	} else {
		if !u.Admin {
			q += ` AND EXISTS (SELECT 1 FROM shares WHERE id=share_id AND owner_id=? AND created<=ts)`
			args = append(args, u.ID)
		}
		if fc, fargs := u.lim.foldersCond("path", permRead); fc != "" {
			q += ` AND EXISTS (SELECT 1 FROM shares WHERE id=share_id AND created<=ts AND mode='link' AND ` + fc + `)`
			args = append(args, fargs...)
		}
		if u.lim != nil { // an AI: nothing of links to other devices, which it can't see, or of deleted ones, which could have been that
			q += ` AND EXISTS (SELECT 1 FROM shares WHERE id=share_id AND created<=ts AND NOT ` + farSQL + `)`
		}
		q += ` ORDER BY id DESC LIMIT ?`
	}
	args = append(args, limit)
	rows, err := a.st.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShareEvent{}
	for rows.Next() {
		var e ShareEvent
		_ = rows.Scan(&e.TS, &e.Kind, &e.IP, &e.UA, &e.Detail, &e.Share, &e.Who)
		out = append(out, e)
	}
	return out, rows.Err()
}

func qrPNG(text string, size int) ([]byte, error) {
	if size < 128 || size > 2048 {
		size = 512
	}
	return qrcode.Encode(text, qrcode.Medium, size)
}

// ---- public share pages ----

// assetVersion goes on the address of what a page loads, so that no browser goes on with
// the files of the version before.
func assetVersion() string { return version + "-" + strconv.FormatInt(startTime.Unix(), 36) }

func hasThumb(e Entry) bool { return !e.IsDir && thumbExts[e.Ext] }

var shareTmpl = template.Must(template.New("").Funcs(template.FuncMap{
	"size":    humanSize,
	"version": assetVersion,
	"thumb":   hasThumb,
	"date":    func(t int64) string { return time.Unix(t, 0).Format("Jan 2, 2006 15:04") },
	"join":    func(a, b string) string { return strings.TrimPrefix(a+"/"+b, "/") },
	"kindv":   func(k string) bool { return k == "image" || k == "video" || k == "audio" },
}).ParseFS(webFS, "web/share.html"))

// visitTmpl is the same page in the look of the consumer edition (internal/look).
var visitTmpl = template.Must(template.New("").Funcs(template.FuncMap{
	"size":    sizeWords,
	"version": assetVersion,
	"thumb":   hasThumb,
	"date": func(t int64) string {
		if d := time.Unix(t, 0); time.Until(d).Abs() > 300*24*time.Hour {
			return d.Format("Jan 2, 2006, 3:04 PM")
		} else {
			return d.Format("Jan 2, 3:04 PM")
		}
	},
	"iso":  func(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) },
	"day":  func(t int64) string { return time.Unix(t, 0).Format("Jan 2, 2006") },
	"join": func(a, b string) string { return strings.TrimPrefix(a+"/"+b, "/") },
	"icon": visitIcon,
}).ParseFS(webFS, "web/visit.html"))

// the app's own icons (web/app/util.js)
var visitIcons = map[string]string{
	"file":     "M7 3.5h6.5L18.5 8.5V19a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5zM13.5 3.5v5h5",
	"image":    "M5.5 4.5h13a1.5 1.5 0 0 1 1.5 1.5v12a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 18V6a1.5 1.5 0 0 1 1.5-1.5zM4 16l4.5-4.5 4 4 2.5-2.5 5 4.5M15.2 9h.01",
	"video":    "M4.5 6h10A1.5 1.5 0 0 1 16 7.5v9a1.5 1.5 0 0 1-1.5 1.5h-10A1.5 1.5 0 0 1 3 16.5v-9A1.5 1.5 0 0 1 4.5 6zM16 10.5l5-2.5v8l-5-2.5",
	"audio":    "M9 17.5V6l10-2v11.5M9 17.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zM19 15.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0z",
	"doc":      "M7 3.5h6.5L18.5 8.5V19a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5zM13.5 3.5v5h5M9 12.5h6M9 16h4",
	"archive":  "M4 5h16v4H4zM5.5 9v9A1.5 1.5 0 0 0 7 19.5h10a1.5 1.5 0 0 0 1.5-1.5V9M10 12.5h4",
	"code":     "M8.5 7.5L4 12l4.5 4.5M15.5 7.5L20 12l-4.5 4.5",
	"3d":       "M12 3.5l7.5 4.25v8.5L12 20.5l-7.5-4.25v-8.5zM4.5 7.75L12 12l7.5-4.25M12 12v8.5",
	"download": "M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14",
	"upload":   "M12 15V4M7.5 8.5L12 4l4.5 4.5M5 19.5h14",
	"back":     "M14.5 6l-6 6 6 6",
	"chevron":  "M9.5 6l6 6-6 6",
}

func visitIcon(kind string) template.HTML {
	if kind == "folder" {
		return `<svg class="i folder" viewBox="0 0 24 24" aria-hidden="true"><path class="f-back" d="M2.5 6.7c0-1.2.9-2.1 2.1-2.1h4c.6 0 1.1.2 1.5.6l1.5 1.5h7.8c1.2 0 2.1.9 2.1 2.1V14h-19z"/><path class="f-front" d="M2.5 10.5c0-1.1.8-1.9 1.9-1.9h15.2c1.1 0 1.9.8 1.9 1.9v6.8c0 1.2-.9 2.1-2.1 2.1H4.6c-1.2 0-2.1-.9-2.1-2.1z"/></svg>`
	}
	d := visitIcons[kind]
	if d == "" {
		d = visitIcons["file"]
	}
	return template.HTML(`<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="` + d + `"/></svg>`)
}

type sharePage struct {
	S         Share
	Title     string
	Sub       string // path inside a folder share
	Crumbs    []crumb
	Entries   []Entry
	File      *Entry
	Preview   string // image | video | audio | pdf | text | ""
	State     string
	NeedPW    bool
	PWError   bool
	Uploaded  int
	MaxUpload int64

	Prev, Next string // the files beside this one
	Door       *doorPage
}

// At is the address of a file or folder in the link, or of what to do with it.
func (p sharePage) At(sub, action string) string {
	u := "/s/" + p.S.ID
	if action != "" {
		u += "/" + action
	}
	if sub != "" {
		u += "?p=" + url.QueryEscape(sub)
	}
	return u
}

func (p sharePage) Here() string { return path.Base(p.Sub) }

// Above is the way back up.
func (p sharePage) Above() []crumb { return p.Crumbs[:max(len(p.Crumbs)-1, 0)] }

// Tiles: a folder of pictures is looked through, not read.
func (p sharePage) Tiles() bool {
	n := 0
	for _, e := range p.Entries {
		if thumbExts[e.Ext] {
			n++
		}
	}
	return n > 0 && n*4 >= len(p.Entries)*3
}

func (p sharePage) Holds() string {
	dirs, files, bytes := 0, 0, int64(0)
	for _, e := range p.Entries {
		if e.IsDir {
			dirs++
		} else {
			files, bytes = files+1, bytes+e.Size
		}
	}
	count := func(n int, what string) string {
		if n != 1 {
			what += "s"
		}
		return fmt.Sprintf("%d %s", n, what)
	}
	switch {
	case dirs == 0:
		return count(files, "file") + ", " + humanSize(bytes)
	case files == 0:
		return count(dirs, "folder")
	}
	return count(dirs, "folder") + ", " + count(files, "file")
}

// beside finds the files before and after the one shown, in the order of the list.
func (p *sharePage) beside(all []Entry) {
	sortEntries(all)
	dir, was, seen := strings.TrimSuffix(p.Sub, path.Base(p.Sub)), "", false
	for _, e := range all {
		if e.IsDir {
			continue
		}
		if seen {
			p.Next = dir + e.Name
			return
		}
		if e.Name == path.Base(p.Sub) {
			p.Prev, seen = was, true
		}
		was = dir + e.Name
	}
}

type crumb struct{ Name, Sub string }

// shareTarget resolves the share's root and an optional sub-path inside it, which
// the owner must still be allowed to share (a carved-out subfolder stays hidden).
func (a *App) shareTarget(s Share, owner *User, sub string) (abs, rel string, err error) {
	sub = cleanRel(sub)
	if s.Mode == "drop" {
		return "", "", errNotAllowed
	}
	if sub != "" && !s.IsDir {
		return "", "", errNotAllowed
	}
	rel = s.Path
	if sub != "" {
		rel = s.Path + "/" + sub
	}
	abs, rel, err = a.resolve(rel)
	if err != nil {
		return "", "", err
	}
	if rel != s.Path && !strings.HasPrefix(rel, s.Path+"/") {
		return "", "", errNotAllowed
	}
	if !owner.can(rel, permShare) {
		return "", "", errNotAllowed
	}
	return abs, rel, nil
}

func (a *App) pwCookieName(id string) string { return "bs_" + id }

func (a *App) setSharePW(w http.ResponseWriter, r *http.Request, s Share) {
	exp := strconv.FormatInt(now()+12*3600, 10)
	http.SetCookie(w, &http.Cookie{Name: a.pwCookieName(s.ID), Value: exp + "." + a.sign(s.ID+"|"+s.pwHash+"|"+exp), Path: "/s/" + s.ID, HttpOnly: true, Secure: a.isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 12 * 3600})
}

func (a *App) sharePWOK(r *http.Request, s Share) bool {
	if s.pwHash == "" {
		return true
	}
	c, err := r.Cookie(a.pwCookieName(s.ID))
	if err != nil {
		return false
	}
	exp, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	e, _ := strconv.ParseInt(exp, 10, 64)
	if e < now() {
		return false
	}
	return hmacEqual(sig, a.sign(s.ID+"|"+s.pwHash+"|"+exp))
}

// Limits on guessing, per client IP and per link.
const (
	enumLimit     = 30 // unknown link ids per IP per 15 minutes
	sharePWLimit  = 10 // wrong share passwords per IP per 15 minutes
	linkPWLimit   = 50 // wrong passwords for one link per hour, from all IPs together
	guessWindow   = 15 * time.Minute
	linkPWWindow  = time.Hour
	shareNoStore  = "private, no-store"
	enumKeyPrefix = "enum:"
)

func (a *App) handleShare(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	action := r.PathValue("action")
	// Share content is private: no proxy (Nginx Proxy Manager can cache) and no
	// browser cache should keep a copy.
	w.Header().Set("Cache-Control", shareNoStore)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	// Guessing link ids (custom names are shorter than random ones) is throttled.
	enumKey := enumKeyPrefix + limitIP(a.clientIP(r))
	if !a.limiter.take(enumKey, enumLimit, guessWindow) {
		a.renderShare(w, http.StatusTooManyRequests, sharePage{State: "throttled", Title: "Too many tries"})
		return
	}
	s, err := a.getShare(id)
	if err != nil || s.Mode == "receive" { // those have a code, not a page here
		a.renderShare(w, http.StatusNotFound, sharePage{State: "missing", Title: "Link not found"})
		return
	}
	a.limiter.refund(enumKey) // only misses count
	if s.Limited {
		if r = a.peopleGate(w, r, s, action); r == nil {
			return
		}
	} else if a.with != nil && doorAction(action) { // the page in front is still open somewhere
		http.Redirect(w, r, "/s/"+s.ID, http.StatusSeeOther)
		return
	}
	owner := a.shareOwner(s)
	s.State = a.shareStateFor(&s, owner)
	// A browser that was already counted for a file may keep fetching it after the
	// limit is reached (resuming, seeking in a video).
	resuming := s.State == "used-up" && (action == "dl" || action == "raw") && a.resumeOK(r, s, cleanRel(r.URL.Query().Get("p")))
	if s.State != "active" && !resuming {
		a.renderShare(w, http.StatusGone, sharePage{S: s, State: s.State, Title: s.Label})
		return
	}
	if action == "qr.png" {
		png, err := qrPNG(a.linkURL(r, s.ID), atoiDef(r.URL.Query().Get("size"), 512))
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
		return
	}

	// password gate
	if action == "auth" && r.Method == http.MethodPost {
		key, linkKey := "share:"+limitIP(a.clientIP(r)), "sharepw:"+s.ID
		if !a.limiter.take(key, sharePWLimit, guessWindow) {
			a.renderShare(w, http.StatusTooManyRequests, sharePage{S: s, Title: s.Label, State: "locked"})
			return
		}
		if !a.limiter.take(linkKey, linkPWLimit, linkPWWindow) {
			a.limiter.refund(key)
			a.renderShare(w, http.StatusTooManyRequests, sharePage{S: s, Title: s.Label, State: "locked"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if bcrypt.CompareHashAndPassword([]byte(s.pwHash), []byte(r.PostFormValue("password"))) != nil {
			a.logShare(r, s.ID, "password-fail", "")
			a.renderShare(w, http.StatusUnauthorized, sharePage{S: s, Title: s.Label, Sub: cleanRel(r.PostFormValue("p")), NeedPW: true, PWError: true, State: "active"})
			return
		}
		a.limiter.refund(key)
		a.limiter.refund(linkKey)
		a.setSharePW(w, r, s)
		http.Redirect(w, r, sharePage{S: s}.At(cleanRel(r.PostFormValue("p")), ""), http.StatusSeeOther)
		return
	}
	if !a.sharePWOK(r, s) {
		a.renderShare(w, http.StatusUnauthorized, sharePage{S: s, Title: s.Label, Sub: cleanRel(r.URL.Query().Get("p")), NeedPW: true, State: "active"})
		return
	}
	if s.pwHash != "" && action == "send-check" {
		a.setSharePW(w, r, s) // a send may take longer than the password lasts
	}

	if s.Mode == "drop" {
		a.handleDrop(w, r, s, action)
		return
	}
	if s.Mode == "collection" {
		a.handleCollection(w, r, s, owner, action)
		return
	}
	if s.Device != "" {
		a.handleFar(w, r, s, owner, action)
		return
	}

	sub := r.URL.Query().Get("p")
	abs, rel, err := a.shareTarget(s, owner, sub)
	if err != nil {
		a.renderShare(w, http.StatusNotFound, sharePage{S: s, Title: s.Label, State: "missing"})
		return
	}
	info, err := os.Stat(abs)
	if err != nil {
		a.renderShare(w, http.StatusNotFound, sharePage{S: s, Title: s.Label, State: "missing"})
		return
	}

	switch action {
	case "dl", "raw":
		if info.IsDir() {
			httpErr(w, 400, "use zip for folders")
			return
		}
		if !a.gateDownload(w, r, s, cleanRel(sub), action == "dl") {
			return
		}
		a.serveFile(w, r, abs, info, action == "dl")
		return
	case "thumb":
		a.serveThumb(w, r, abs, info)
		return
	case "zip":
		if !info.IsDir() {
			httpErr(w, 400, "not a folder")
			return
		}
		if !a.countDownload(s) {
			a.renderShare(w, http.StatusGone, sharePage{S: s, State: "used-up", Title: s.Label})
			return
		}
		a.logShare(r, s.ID, "zip", strings.TrimPrefix(strings.TrimPrefix(rel, s.Path), "/"))
		a.streamZipMany(w, info.Name(), []zipSource{{Abs: abs, Name: info.Name(), Lib: rel}}, zipAllow(owner, permShare))
		return
	case "":
	default:
		http.NotFound(w, r)
		return
	}

	sub = cleanRel(sub)
	if sub == "" {
		a.logShare(r, s.ID, "view", "")
	}
	a.renderShare(w, 200, a.pageOf(s, sub, a.linkHas(s, owner, abs, rel, info, sub, a.netspline())))
}

// pageOf is the page of what is at sub in the link s.
func (a *App) pageOf(s Share, sub string, p linkPage) sharePage {
	pg := sharePage{S: s, Title: cmp.Or(s.Label, p.Entry.Name), Sub: sub, State: "active"}
	if s.IsDir {
		pg.Crumbs = []crumb{{Name: path.Base(s.Path), Sub: ""}}
		if pg.Sub != "" {
			acc := ""
			for _, seg := range strings.Split(pg.Sub, "/") {
				acc = strings.TrimPrefix(acc+"/"+seg, "/")
				pg.Crumbs = append(pg.Crumbs, crumb{Name: seg, Sub: acc})
			}
		}
	}
	if p.Entry.IsDir {
		pg.Entries = p.Entries
	} else {
		pg.File, pg.Preview = &p.Entry, previewKind(p.Entry)
		pg.beside(p.Entries)
	}
	return pg
}

// entriesFor lists the folder abs as visitors may see it. lib is its path in the library,
// "" for an upload folder, and sub its path inside the link.
func (a *App) entriesFor(owner *User, abs, lib, sub string) (out []Entry) {
	des, _ := os.ReadDir(abs)
	for _, d := range des {
		if a.idx.excluded(d.Name()) || d.Type()&os.ModeSymlink != 0 {
			continue
		}
		if lib != "" && !owner.canReach(lib+"/"+d.Name(), permShare) {
			continue
		}
		fi, err := d.Info()
		if err != nil || (!fi.IsDir() && !fi.Mode().IsRegular()) {
			continue
		}
		out = append(out, entryFromInfo(strings.TrimPrefix(sub+"/"+d.Name(), "/"), fi))
	}
	return out
}

// netspline: this is the consumer edition, on someone's computer or as a server that
// signs in their devices. Its visitors see its look; Burrow's keep the page they know.
func (a *App) netspline() bool { return a.cfg.App || a.showsApp() }

// countsAsDownload is false for range requests that resume past byte 0.
func countsAsDownload(r *http.Request) bool {
	rg := strings.TrimSpace(r.Header.Get("Range"))
	return rg == "" || strings.HasPrefix(rg, "bytes=0-")
}

// gateDownload decides whether a file request (download or in-browser view) uses
// up a download, and refuses it when the limit is reached.
//
// On a link with a limit, each browser counts once per file: its first request
// counts and earns a signed 6-hour resume cookie for that file, and its later
// requests for the same file (resuming, seeking in a video, downloading after a
// preview) are free. Every other request counts, so no Range trick and no preview
// fetches a file without using up the limit. On a link without a limit only
// downloads starting at byte 0 count, for the statistics.
func (a *App) gateDownload(w http.ResponseWriter, r *http.Request, s Share, sub string, download bool) bool {
	if s.MaxDL == 0 {
		if download && countsAsDownload(r) {
			a.countDownload(s)
			a.logShare(r, s.ID, "download", sub)
		}
		return true
	}
	if a.resumeOK(r, s, sub) {
		return true
	}
	if s.State != "active" || !a.countDownload(s) {
		a.renderShare(w, http.StatusGone, sharePage{S: s, State: "used-up", Title: s.Label})
		return false
	}
	a.logShare(r, s.ID, "download", sub)
	a.grantResume(w, r, s, sub)
	return true
}

// resumeCookie has a name per file, so that opening the next one of a folder doesn't undo
// what the first was counted for. The cookies' path is the link.
func resumeCookie(sub string) string { return "br_" + sha(sub)[:10] }

const resumeFiles = 40 // more cookies make a header some proxies refuse

// grantResume lets this browser fetch the rest of a file it was counted for (6 hours).
func (a *App) grantResume(w http.ResponseWriter, r *http.Request, s Share, sub string) {
	var had []string
	for _, c := range r.Cookies() {
		if strings.HasPrefix(c.Name, "br_") {
			had = append(had, c.Name)
		}
	}
	for _, name := range had[:max(len(had)+1-resumeFiles, 0)] { // browsers send the oldest first
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/s/" + s.ID, HttpOnly: true, Secure: a.isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	}
	exp := strconv.FormatInt(now()+6*3600, 10)
	http.SetCookie(w, &http.Cookie{Name: resumeCookie(sub), Value: exp + "." + a.sign("resume|"+s.ID+"|"+sub+"|"+exp), Path: "/s/" + s.ID, HttpOnly: true, Secure: a.isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 6 * 3600})
}

func (a *App) resumeOK(r *http.Request, s Share, sub string) bool {
	c, err := r.Cookie(resumeCookie(sub))
	if err != nil {
		return false
	}
	exp, sig, ok := strings.Cut(c.Value, ".")
	if e, _ := strconv.ParseInt(exp, 10, 64); !ok || e < now() {
		return false
	}
	return hmacEqual(sig, a.sign("resume|"+s.ID+"|"+sub+"|"+exp))
}

// countDownload atomically consumes one download from a limited share.
func (a *App) countDownload(s Share) bool {
	res, err := a.st.exec(`UPDATE shares SET dl=dl+1 WHERE id=? AND (max_dl=0 OR dl<max_dl)`, s.ID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

func previewKind(e Entry) string {
	switch e.Kind {
	case "image":
		switch e.Ext {
		case "jpg", "jpeg", "png", "gif", "webp", "svg", "avif", "bmp":
			return "image"
		}
	case "video":
		switch e.Ext {
		case "mp4", "webm", "m4v", "mov":
			return "video"
		}
	case "audio":
		switch e.Ext {
		case "mp3", "m4a", "ogg", "opus", "wav", "flac", "aac":
			return "audio"
		}
	}
	if e.Ext == "pdf" {
		return "pdf"
	}
	if (e.Kind == "code" || e.Ext == "txt" || e.Ext == "md" || e.Ext == "csv" || e.Ext == "log") && e.Size < 2<<20 {
		return "text"
	}
	return ""
}

func (a *App) renderShare(w http.ResponseWriter, code int, pg sharePage) {
	pg.MaxUpload = a.maxUploadBytes()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'")
	w.WriteHeader(code)
	t, name := shareTmpl, "share.html"
	if a.netspline() {
		t, name = visitTmpl, "visit.html"
	}
	if err := t.ExecuteTemplate(w, name, pg); err != nil {
		log.Printf("share template: %v", err)
	}
}

// programLink gives a visitor who has a lot to send the page with the sending program. The
// program needs a code, so the link gets one, for the same folder and with the same end. A
// new password or a limit ends the code (patchShare).
func (a *App) programLink(w http.ResponseWriter, r *http.Request, s Share) {
	server := a.codeServer(a.baseURL(r))
	if r.Method != http.MethodPost || s.Mode != "drop" || !s.InLibrary || s.maxDrop > 0 || a.maxUploadBytes() > 0 || !a.netspline() || (server == a.baseURL(r) && !a.sendPage().Has()) {
		http.NotFound(w, r)
		return
	}
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	s, err := a.getShare(s.ID) // a limit may have come in the meantime
	if err != nil || s.Limited || s.maxDrop > 0 {
		http.NotFound(w, r)
		return
	}
	c := receive.Code{Server: server}
	get := func() error {
		return a.st.db.QueryRow(`SELECT secret FROM receives WHERE share_id=?`, s.ID).Scan(&c.Secret)
	}
	if get() != nil {
		if err := a.saveReceive(s.ID, 0); err != nil || get() != nil {
			httpErr(w, 500, "could not make a code")
			return
		}
	}
	writeJSON(w, map[string]string{"url": c.Link()})
}

// maxUploadBytes is the size limit per uploaded file an admin has set; 0 is none.
func (a *App) maxUploadBytes() int64 {
	mb, _ := strconv.ParseInt(a.st.get("max_upload_mb"), 10, 64)
	return min(max(mb, 0), math.MaxInt64>>21) << 20
}

// ---- file drop (upload-only links) ----

func (a *App) handleDrop(w http.ResponseWriter, r *http.Request, s Share, action string) {
	dir := a.uploadDir(s) // created by the first upload
	if action == "upload" && r.Method == http.MethodPost {
		n, err := a.receiveUploads(w, r, s, dir, true)
		if err != nil {
			httpErr(w, uploadErrCode(err), err.Error())
			return
		}
		if r.Header.Get("Accept") == "application/json" {
			writeJSON(w, map[string]int{"saved": n})
			return
		}
		if s.Mode == "collection" {
			http.Redirect(w, r, fmt.Sprintf("/s/%s?uploaded=%d", s.ID, n), http.StatusSeeOther)
			return
		}
		a.renderShare(w, 200, sharePage{S: s, Title: s.Label, State: "active", Uploaded: n})
		return
	}
	if action == "send-program" {
		a.programLink(w, r, s)
		return
	}
	if send, ok := strings.CutPrefix(action, "send-"); ok {
		if send == "line" && r.Method == http.MethodGet {
			a.serveLine(w, r, func(w http.ResponseWriter, r *http.Request, action string) {
				r.SetPathValue("action", "send-"+action)
				a.handleShare(w, r)
			})
			return
		}
		a.handleFolderSend(w, r, a.shareDest(s, true), send)
		return
	}
	if action != "" {
		a.handleDropUpload(w, r, s, dir, action)
		return
	}
	a.logShare(r, s.ID, "view", "")
	a.renderShare(w, 200, sharePage{S: s, Title: s.Label, State: "active"})
}

func safeFileName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, n)
	n = strings.TrimLeft(strings.TrimSpace(n), ".")
	if n == "" {
		n = "upload"
	}
	if len(n) > 200 {
		ext := filepath.Ext(n)
		n = n[:200-len(ext)] + ext
	}
	return n
}

func createUnique(dir, name string) (*os.File, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		cand := name
		if i > 1 {
			cand = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		f, err := os.OpenFile(filepath.Join(dir, cand), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o664)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	return nil, errors.New("too many files with that name")
}

// ---- file serving helpers ----

func (a *App) serveFile(w http.ResponseWriter, r *http.Request, abs string, info os.FileInfo, attachment bool) {
	f, err := a.openNoFollow(abs)
	if err != nil {
		httpErr(w, 404, "not found")
		return
	}
	defer f.Close()
	fileHeaders(w, info.Name(), attachment)
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// fileHeaders says what a file called name is served as.
func fileHeaders(w http.ResponseWriter, name string, attachment bool) {
	w.Header().Set("Content-Type", safeContentType(w, name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private")
	}
	disp := "inline"
	if attachment {
		disp = "attachment"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
}

func zipHeaders(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": safeFileName(name) + ".zip"}))
}

// safeContentType is the type to serve a file named name as. A shared HTML or
// SVG file never runs script on our origin.
func safeContentType(w http.ResponseWriter, name string) string {
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	if strings.HasPrefix(ctype, "text/html") || strings.HasPrefix(ctype, "image/svg") || strings.Contains(ctype, "javascript") || strings.Contains(ctype, "xml") {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'")
		if strings.HasPrefix(ctype, "text/html") || strings.Contains(ctype, "javascript") {
			ctype = "text/plain; charset=utf-8"
		}
	}
	return ctype
}

// zipSource is one top-level entry in a zip: a file or folder on disk, its name in
// the zip, and its library path ("" for files that live in an upload folder).
type zipSource struct{ Abs, Name, Lib string }

// zipAllow returns the permission filter for zipping on behalf of u (nil: everything).
// Folders are entered if u may reach something inside; files need the permission itself.
func zipAllow(u *User, p perm) func(rel string, dir bool) bool {
	if u == nil {
		return func(string, bool) bool { return false }
	}
	if u.Admin {
		return nil
	}
	return func(rel string, dir bool) bool {
		if dir {
			return u.canReach(rel, p)
		}
		return u.can(rel, p)
	}
}

var copyBufs = sync.Pool{New: func() any { b := make([]byte, 256<<10); return &b }}

// streamZipMany writes each source (file or folder) under its name inside one zip.
// It streams straight from disk with no compression (media is already compressed),
// so it runs at disk speed, needs no temporary file and uses almost no memory.
// allow, if set, is checked for every library path before it goes in.
func (a *App) streamZipMany(w http.ResponseWriter, zipName string, srcs []zipSource, allow func(rel string, dir bool) bool) {
	zipHeaders(w, zipName)
	zw := zip.NewWriter(w)
	defer zw.Close()
	bp := copyBufs.Get().(*[]byte)
	defer copyBufs.Put(bp)
	addFile := func(p, name string, info os.FileInfo) error {
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return nil
		}
		hdr.Name = name
		hdr.Method = zip.Store
		f, err := a.openNoFollow(p)
		if err != nil {
			return nil // left out, rather than there and empty
		}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			f.Close()
			return err
		}
		// hide os.File's WriteTo so the large buffer is used instead of 32 KB reads
		_, err = io.CopyBuffer(fw, struct{ io.Reader }{f}, *bp)
		f.Close()
		return err
	}
	for _, src := range srcs {
		root, err := os.Lstat(src.Abs)
		if err != nil || root.Mode()&os.ModeSymlink != 0 {
			continue
		}
		check := allow
		if src.Lib == "" {
			check = nil // upload-folder files: no library permissions apply
		}
		if check != nil && !check(src.Lib, root.IsDir()) {
			continue
		}
		if !root.IsDir() {
			if err := addFile(src.Abs, src.Name, root); err != nil {
				return
			}
			continue
		}
		err = filepath.WalkDir(src.Abs, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if p == src.Abs {
				return nil
			}
			if a.idx.excluded(d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			rel, _ := filepath.Rel(src.Abs, p)
			rel = filepath.ToSlash(rel)
			if check != nil && !check(src.Lib+"/"+rel, d.IsDir()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
			return addFile(p, src.Name+"/"+rel, info)
		})
		if err != nil {
			return
		}
	}
}

func humanSize(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(u), 0
	for m := n / u; m >= u; m /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// sizeWords is a size as the app writes it (web/app/util.js).
func sizeWords(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d byte%s", n, map[bool]string{true: "", false: "s"}[n == 1])
	}
	v, i := float64(n)/1024, 0
	for ; v >= 999.5 && i < 4; i++ {
		v /= 1024
	}
	digits := 1
	if i == 0 || v >= 99.5 {
		digits = 0
	}
	return fmt.Sprintf("%.*f %cB", digits, v, "KMGTP"[i])
}

func atoiDef(s string, d int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return d
}

var _ = sql.ErrNoRows
