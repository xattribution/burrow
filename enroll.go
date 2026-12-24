package main

// Setting up the device channel between two devices of the same account, with
// signatures in place of a QR code (docs/CONNECT.md section 5). The keys on both
// sides come from the verified device list, so the relay or anyone else in between
// can neither read nor pose as either end.

import (
	"context"
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"burrow/internal/account"
)

const (
	chSig       = 64
	enrollLen   = 1 + 2*chIDLen + 8 + chNonce + chEK + chX + chSig
	enrollHead  = 1 + chIDLen + chNonce + chCT + chX // of the reply, before its signature
	enrollLimit = 30                                 // failed attempts per address per 15 minutes
	enrollSkew  = 5 * time.Minute
)

var enrollMu sync.Mutex // one enrollment at a time: the newest time wins, in order

func (a *App) handleEnroll(w http.ResponseWriter, r *http.Request) {
	roster, me, ok := a.acct.ready()
	if !ok {
		httpErr(w, 404, "not found")
		return
	}
	ipKey := "enroll:" + limitIP(a.clientIP(r))
	if !a.limiter.take(ipKey, enrollLimit, 15*time.Minute) {
		httpErr(w, 429, "too many attempts; wait 15 minutes")
		return
	}
	req, okb := chBody(w, r, 4<<10)
	if !okb {
		return
	}
	if len(req) != enrollLen || hex.EncodeToString(req[1+chIDLen:1+2*chIDLen]) != me.ID() {
		httpErr(w, 400, "bad request")
		return
	}
	from := hex.EncodeToString(req[1 : 1+chIDLen])
	if !roster.Has(from) { // maybe added a moment ago
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		_ = a.acct.refresh(ctx)
		cancel()
		if roster, me, ok = a.acct.ready(); !ok {
			httpErr(w, 404, "not found")
			return
		}
	}
	member, listed := roster.Devices[from]
	signed := req[:enrollLen-chSig]
	if !listed || !member.Verify("enroll", signed, req[enrollLen-chSig:]) {
		httpErr(w, 401, "this device isn't on the account")
		return
	}
	ms := int64(binary.BigEndian.Uint64(req[1+2*chIDLen:]))
	if d := time.Since(time.UnixMilli(ms)); d > enrollSkew || d < -enrollSkew {
		httpErr(w, 400, "the two devices' clocks are more than five minutes apart; set the time on both")
		return
	}
	nonceEnd := 1 + 2*chIDLen + 8 + chNonce
	ct, sx, ss, err := kemReply(req[nonceEnd:nonceEnd+chEK], req[nonceEnd+chEK:nonceEnd+chEK+chX])
	if err != nil {
		httpErr(w, 400, "bad request")
		return
	}
	c := a.acct
	c.mu.Lock()
	owner, name := c.s.Owner, ""
	if d := c.devices[from]; d != nil {
		name = d.P.Name
	}
	c.mu.Unlock()
	u := a.activeUser(owner)
	if u == nil {
		httpErr(w, 403, "this account is turned off")
		return
	}
	if name == "" {
		name = "Device " + account.ShortID(from)
	}

	devID, sNonce := make([]byte, chIDLen), make([]byte, chNonce)
	_, _ = rand.Read(devID)
	_, _ = rand.Read(sNonce)
	head := concat([]byte{chVersion}, devID, sNonce, ct, sx)
	th := sha256.Sum256(concat(req, head))
	head = concat(head, me.SignMsg("enrolled", th[:]))
	prk, tr := chPRK(nil, ss, req, head)
	hid := hex.EncodeToString(devID)

	enrollMu.Lock()
	defer enrollMu.Unlock()
	var last int64
	_ = a.st.db.QueryRow(`SELECT coalesce(max(enrolled),0) FROM devices WHERE acct=?`, from).Scan(&last)
	if ms <= last { // a recorded request sent again
		httpErr(w, 409, "replayed message")
		return
	}
	var old []string
	if rows, err := a.st.db.Query(`SELECT id FROM devices WHERE acct=?`, from); err == nil {
		for rows.Next() {
			var id string
			_ = rows.Scan(&id)
			old = append(old, id)
		}
		rows.Close()
	}
	if _, err := a.st.exec(`INSERT INTO devices(id,user_id,name,platform,model,app_version,key,created,last_seen,last_ip,last_via,acct,enrolled) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		hid, u.ID, trunc(name, 80), member.Kind, "", "", chExpand(prk, "burrow-v1 device key"), now(), now(), a.clientIP(r), a.via(r), from, ms); err != nil {
		httpErr(w, 500, "could not save the device")
		return
	}
	for _, id := range old {
		_, _ = a.st.exec(`DELETE FROM devices WHERE id=?`, id)
		a.dropDeviceSessions(id, 0)
	}
	a.limiter.refund(ipKey)
	log.Printf("account: %s device %s connected", member.Kind, account.ShortID(from))
	payload, _ := json.Marshal(a.serverInfo(u, hid, name, r))
	chReply(w, concat(head, chSeal(chExpand(prk, "burrow-v1 pair payload"), payload, tr)))
}

// ---- the other end ----

type kemPair struct {
	dk *mlkem.DecapsulationKey768
	x  *ecdh.PrivateKey
}

func newKemPair() (kemPair, error) {
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return kemPair{}, err
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	return kemPair{dk, x}, err
}

func (k kemPair) offer() []byte {
	return concat(k.dk.EncapsulationKey().Bytes(), k.x.PublicKey().Bytes())
}

func (k kemPair) finish(ct, sx []byte) ([]byte, error) {
	s1, err := k.dk.Decapsulate(ct)
	if err != nil {
		return nil, errChFrame
	}
	pub, err := ecdh.X25519().NewPublicKey(sx)
	if err != nil {
		return nil, errChFrame
	}
	s2, err := k.x.ECDH(pub)
	if err != nil {
		return nil, errChFrame
	}
	return append(s1, s2...), nil
}

type peerInfo struct {
	Roster struct {
		Seq  int    `json:"seq"`
		Head string `json:"head"`
	} `json:"roster"`
}

// enrollWith runs the client side against post, which sends bytes to the other
// device's /api/d/enroll and returns the reply.
func enrollWith(me *account.Identity, to string, peer account.Public, post func(path string, body []byte) (int, []byte, error)) (devID, dk []byte, info peerInfo, code int, err error) {
	kp, err := newKemPair()
	if err != nil {
		return nil, nil, info, 0, err
	}
	mine, _ := hex.DecodeString(me.ID())
	theirs, err := hex.DecodeString(to)
	if err != nil {
		return nil, nil, info, 0, errChFrame
	}
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(time.Now().UnixMilli()))
	body := concat([]byte{chVersion}, mine, theirs, ms[:], account.Random(chNonce), kp.offer())
	req := concat(body, me.SignMsg("enroll", body))
	code, reply, err := post("/api/d/enroll", req)
	if err != nil || code != 200 {
		return nil, nil, info, code, err
	}
	if len(reply) < enrollHead+chSig+chTag {
		return nil, nil, info, code, errChFrame
	}
	head := reply[:enrollHead+chSig]
	th := sha256.Sum256(concat(req, head[:enrollHead]))
	if !peer.Verify("enrolled", th[:], head[enrollHead:]) {
		return nil, nil, info, code, errChAuth
	}
	ss, err := kp.finish(reply[1+chIDLen+chNonce:1+chIDLen+chNonce+chCT], reply[enrollHead-chX:enrollHead])
	if err != nil {
		return nil, nil, info, code, err
	}
	prk, tr := chPRK(nil, ss, req, head)
	payload, err := chOpen(chExpand(prk, "burrow-v1 pair payload"), reply[len(head):], tr)
	if err != nil {
		return nil, nil, info, code, err
	}
	_ = json.Unmarshal(payload, &info)
	return reply[1 : 1+chIDLen], chExpand(prk, "burrow-v1 device key"), info, code, nil
}

func readAllLimited(r io.Reader, n int64) ([]byte, error) { return io.ReadAll(io.LimitReader(r, n)) }
