// Command interop answers questions about internal/account for the Kotlin tests, one
// JSON object per line, so the two implementations are compared on real data. It is
// only built by android/shared's tests.
package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"burrow/internal/account"
)

type msg struct {
	Op      string          `json:"op"`
	Account string          `json:"account,omitempty"`
	Seed    []byte          `json:"seed,omitempty"`
	Public  *account.Public `json:"public,omitempty"`
	Entries []account.Entry `json:"entries,omitempty"`
	Kind    string          `json:"kind,omitempty"`
	Manager bool            `json:"manager,omitempty"`
	IDs     []string        `json:"ids,omitempty"`
	Epoch   int             `json:"epoch,omitempty"`
	Data    []byte          `json:"data,omitempty"`
	Context []byte          `json:"context,omitempty"`
	Label   string          `json:"label,omitempty"`
	Root    string          `json:"root,omitempty"`
	RN      []byte          `json:"rn,omitempty"`
	RM      []byte          `json:"rm,omitempty"`
	Text    string          `json:"text,omitempty"`
	URL     string          `json:"url,omitempty"`
	Seq     int             `json:"seq,omitempty"`
	Head    string          `json:"head,omitempty"`
	Error   string          `json:"error,omitempty"`
}

func answer(q msg) (a msg) {
	fail := func(err error) msg { return msg{Error: err.Error()} }
	var me *account.Identity
	var err error
	if q.Seed != nil {
		if me, err = account.IdentityFromSeed(q.Seed); err != nil {
			return fail(err)
		}
	}
	list := func(r *account.Roster, made *account.Identity) msg {
		seq, head := r.Head()
		out := msg{Entries: r.Entries, Seq: seq, Head: head, Root: r.Root(), Epoch: r.Epoch, IDs: r.IDs(), Text: r.RecoveryBy()}
		if made != nil {
			out.Seed = made.Seed()
		}
		return out
	}
	var r *account.Roster
	if q.Entries != nil {
		if r, err = account.Verify(q.Account, q.Entries); err != nil {
			return fail(err)
		}
	}
	var made *account.Identity
	switch q.Op {
	case "identity":
		return msg{Root: me.ID(), Public: &me.Public}
	case "start":
		r, made, err = account.Start(q.Account, me, q.Kind)
	case "verify":
	case "add":
		r, _, err = r.Add(me, *q.Public, q.Kind, q.Manager)
	case "invite":
		r, _, made, err = r.NewInvite(me, q.Manager, time.Hour)
	case "remove":
		r, _, err = r.Remove(me, q.IDs...)
	case "recover":
		r, _, made, err = r.NewRecovery(me)
	case "void":
		r, _, err = r.Void(me, q.IDs...)
	case "key":
		k, err := r.Key(me, q.Epoch)
		if err != nil {
			return fail(err)
		}
		return msg{Data: k}
	case "seal":
		b, err := q.Public.SealTo(q.Data, q.Context)
		if err != nil {
			return fail(err)
		}
		return msg{Data: b}
	case "open":
		b, err := me.Open(q.Data, q.Context)
		if err != nil {
			return fail(err)
		}
		return msg{Data: b}
	case "sealwith":
		return msg{Data: account.SealWith(q.Context, q.Data, q.Label)}
	case "openwith":
		b, err := account.OpenWith(q.Context, q.Data, q.Label)
		if err != nil {
			return fail(err)
		}
		return msg{Data: b}
	case "sas":
		return msg{Data: account.Commit(*q.Public, q.RN), Text: account.SAS(q.Account, q.Root, *q.Public, q.RN, q.RM)}
	case "code":
		return msg{Text: account.EncodeCode(q.Label, q.Data)}
	case "decode":
		b, err := account.DecodeCode(q.Label, q.Text)
		if err != nil {
			return fail(err)
		}
		return msg{Data: b}
	case "auth": // text is the Authorization header, kind the method, data the body, manager a streamed one
		req, err := http.NewRequest(q.Kind, q.URL, strings.NewReader(string(q.Data)))
		if err != nil {
			return fail(err)
		}
		req.Header.Set("Authorization", q.Text)
		h, err := account.ParseAuth(req)
		if err == nil {
			err = h.Check(*q.Public, req, q.Data, q.Manager)
		}
		if err != nil {
			return fail(err)
		}
		return msg{Text: h.ID}
	default:
		return msg{Error: "unknown op"}
	}
	if err != nil {
		return fail(err)
	}
	return list(r, made)
}

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 64<<20)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var q msg
		a := msg{Error: "bad question"}
		if json.Unmarshal(in.Bytes(), &q) == nil {
			a = answer(q)
		}
		if out.Encode(a) != nil {
			return
		}
	}
}
