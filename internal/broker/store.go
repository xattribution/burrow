package broker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"burrow/internal/account"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS settings (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS accounts (
  id TEXT PRIMARY KEY,
  iss TEXT NOT NULL,               -- who signed the person in, and their id there: the identity
  sub TEXT NOT NULL,
  provider TEXT NOT NULL,
  email TEXT NOT NULL DEFAULT '',  -- shown and sent to Stripe, never used to find an account
  created INTEGER NOT NULL,
  trial_end INTEGER NOT NULL,
  customer TEXT NOT NULL DEFAULT '',
  subscription TEXT NOT NULL DEFAULT '',
  sub_status TEXT NOT NULL DEFAULT '',
  period_end INTEGER NOT NULL DEFAULT 0,
  past_due_since INTEGER NOT NULL DEFAULT 0,
  checkout_url TEXT NOT NULL DEFAULT '',
  checkout_kind TEXT NOT NULL DEFAULT '',
  checkout_id TEXT NOT NULL DEFAULT '',
  checkout_until INTEGER NOT NULL DEFAULT 0,
  UNIQUE(iss, sub)
);
CREATE INDEX IF NOT EXISTS accounts_customer ON accounts(customer);
CREATE TABLE IF NOT EXISTS devices (
  id TEXT PRIMARY KEY,
  account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  public TEXT NOT NULL,
  created INTEGER NOT NULL,
  signed_in INTEGER NOT NULL DEFAULT 0,
  last_seen INTEGER NOT NULL DEFAULT 0,
  removed INTEGER NOT NULL DEFAULT 0,
  host TEXT NOT NULL UNIQUE,
  blocked INTEGER NOT NULL DEFAULT 0,
  epoch INTEGER NOT NULL DEFAULT 0,
  sealed BLOB
);
CREATE INDEX IF NOT EXISTS devices_account ON devices(account);
CREATE TABLE IF NOT EXISTS entries (
  account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  body BLOB NOT NULL,
  sig BLOB NOT NULL,
  PRIMARY KEY(account, seq)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS joins (
  id TEXT PRIMARY KEY,
  account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  device TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  hash BLOB NOT NULL,
  created INTEGER NOT NULL,
  expires INTEGER NOT NULL,
  ip TEXT NOT NULL,
  challenge BLOB,
  reveal BLOB
);
CREATE INDEX IF NOT EXISTS joins_account ON joins(account);
CREATE TABLE IF NOT EXISTS usage (
  account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  month TEXT NOT NULL,
  bytes INTEGER NOT NULL,
  PRIMARY KEY(account, month)
);
CREATE TABLE IF NOT EXISTS web_sessions (
  hash TEXT PRIMARY KEY,
  account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  created INTEGER NOT NULL,
  expires INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS logins (
  id TEXT PRIMARY KEY,
  lower TEXT NOT NULL UNIQUE,      -- the username as it is compared
  name TEXT NOT NULL,              -- as it was typed
  hash TEXT NOT NULL,              -- bcrypt
  account TEXT NOT NULL UNIQUE REFERENCES accounts(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS login_keys (
  hash TEXT PRIMARY KEY,
  kind TEXT NOT NULL,              -- invite, reset
  login TEXT REFERENCES logins(id) ON DELETE CASCADE,
  expires INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS codes (  -- for sending files: whose they are, also while that device is off
  handle TEXT PRIMARY KEY,
  device TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  seen INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS codes_device ON codes(device, seen);
CREATE TABLE IF NOT EXISTS stripe_events (id TEXT PRIMARY KEY, ts INTEGER NOT NULL);
`

type store struct {
	db  *sql.DB
	wmu sync.Mutex // SQLite has one writer; serialize in Go instead of retrying on SQLITE_BUSY
}

// synchronous(FULL): a device that was told of a change keeps it, so a power cut must not
// take it from here. The two lists would no longer fit together.
const dsnOpts = "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)"

func openStore(path string) (*store, error) {
	if path == "" {
		return nil, errors.New("no database path given")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+dsnOpts)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("couldn't open the database %s: %w", path, err)
	}
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(f, 0o600)
	}
	return &store{db: db}, nil
}

func (s *store) exec(q string, args ...any) (int64, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	r, err := s.db.Exec(q, args...)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	return n, err
}

// tx runs f as one write. Nothing is kept if it fails.
func (s *store) tx(f func(*sql.Tx) error) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	t, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	if err := f(t); err != nil {
		_ = t.Rollback()
		return err
	}
	return t.Commit()
}

// secret returns a random key that lives as long as the database.
func (s *store) secret() ([]byte, error) {
	if _, err := s.exec(`INSERT OR IGNORE INTO settings(k,v) VALUES('secret',?)`, hex.EncodeToString(account.Random(32))); err != nil {
		return nil, err
	}
	var v string
	if err := s.db.QueryRow(`SELECT v FROM settings WHERE k='secret'`).Scan(&v); err != nil {
		return nil, err
	}
	return hex.DecodeString(v)
}

type acct struct {
	ID, Iss, Sub, Provider, Email string
	Created, TrialEnd             int64
	Customer, Subscription        string
	SubStatus                     string
	PeriodEnd, PastDueSince       int64
	CheckoutURL, CheckoutKind     string
	CheckoutID                    string
	CheckoutUntil                 int64
}

const acctCols = `id,iss,sub,provider,email,created,trial_end,customer,subscription,sub_status,period_end,past_due_since,checkout_url,checkout_kind,checkout_id,checkout_until`

func (s *store) acctWhere(where string, args ...any) (*acct, error) {
	var a acct
	err := s.db.QueryRow(`SELECT `+acctCols+` FROM accounts WHERE `+where, args...).Scan(&a.ID, &a.Iss, &a.Sub, &a.Provider, &a.Email, &a.Created, &a.TrialEnd,
		&a.Customer, &a.Subscription, &a.SubStatus, &a.PeriodEnd, &a.PastDueSince, &a.CheckoutURL, &a.CheckoutKind, &a.CheckoutID, &a.CheckoutUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &a, err
}

func (s *store) account(id string) (*acct, error) { return s.acctWhere(`id=?`, id) }

type device struct {
	ID, Account, Kind          string
	Public                     account.Public
	Created, SignedIn          int64
	LastSeen, Removed, Blocked int64
	Host                       string
	Epoch                      int
	Sealed                     []byte
}

const devCols = `id,account,kind,public,created,signed_in,last_seen,removed,blocked,host,epoch,sealed`

func scanDevice(sc interface{ Scan(...any) error }) (*device, error) {
	var d device
	var pub string
	if err := sc.Scan(&d.ID, &d.Account, &d.Kind, &pub, &d.Created, &d.SignedIn, &d.LastSeen, &d.Removed, &d.Blocked, &d.Host, &d.Epoch, &d.Sealed); err != nil {
		return nil, err
	}
	return &d, json.Unmarshal([]byte(pub), &d.Public)
}

func (s *store) deviceWhere(where string, args ...any) (*device, error) {
	d, err := scanDevice(s.db.QueryRow(`SELECT `+devCols+` FROM devices WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

func (s *store) device(id string) (*device, error) { return s.deviceWhere(`id=?`, id) }

func (s *store) devices(acct string) (map[string]*device, error) {
	rows, err := s.db.Query(`SELECT `+devCols+` FROM devices WHERE account=?`, acct)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out[d.ID] = d
	}
	return out, rows.Err()
}

func (s *store) entries(acct string) ([]account.Entry, error) {
	rows, err := s.db.Query(`SELECT body,sig FROM entries WHERE account=? ORDER BY seq`, acct)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []account.Entry
	for rows.Next() {
		var e account.Entry
		if err := rows.Scan(&e.Body, &e.Sig); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Backup writes a consistent copy of the database at path while the server runs.
func Backup(dbPath, to string) error {
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("no database at %s", dbPath)
	}
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("%s already exists", to)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+dsnOpts)
	if err != nil {
		return err
	}
	defer db.Close()
	// the copy holds emails: nobody else may read it, not even while it is written
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, to); err != nil {
		os.Remove(to)
		return err
	}
	return nil
}

// Restore puts a backup in the database's place. The one it replaces stays next to
// it as connect.db.before-restore. The server must not be running.
func Restore(dbPath string, from io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return err
	}
	tmp := dbPath + ".restoring"
	defer func() {
		for _, end := range []string{"", "-wal", "-shm"} {
			os.Remove(tmp + end)
		}
	}()
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+tmp)
	if err != nil {
		return err
	}
	var ok string
	var n int
	err = db.QueryRow(`PRAGMA integrity_check`).Scan(&ok)
	if err == nil && ok == "ok" {
		err = db.QueryRow(`SELECT count(*) FROM accounts, settings WHERE k='secret'`).Scan(&n)
	}
	db.Close()
	if err != nil || ok != "ok" {
		return errors.New("that file isn't a backup of this server, or it is damaged. Nothing was changed")
	}
	// folds the old write-ahead log into its database, so the kept copy is whole
	if _, err := os.Stat(dbPath); err == nil {
		old, err := openStore(dbPath)
		if err != nil {
			return err
		}
		_, err = old.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		if err = errors.Join(err, old.db.Close()); err != nil {
			return err
		}
		if err := os.Rename(dbPath, dbPath+".before-restore"); err != nil {
			return err
		}
	}
	os.Remove(dbPath + "-wal")
	os.Remove(dbPath + "-shm")
	return os.Rename(tmp, dbPath)
}

// BlockHost turns a share hostname off or on again, for abuse reports.
func BlockHost(dbPath, host string, block bool) error {
	st, err := openExisting(dbPath)
	if err != nil {
		return err
	}
	defer st.db.Close()
	v := 0
	if block {
		v = 1
	}
	n, err := st.exec(`UPDATE devices SET blocked=? WHERE host=?`, v, host)
	if err == nil && n == 0 {
		err = fmt.Errorf("no device has the hostname %s", host)
	}
	return err
}

func randToken(n int) string { return base64.RawURLEncoding.EncodeToString(account.Random(n)) }

func randFrom(alphabet string, n int) string {
	b := make([]byte, 0, n)
	limit := 256 - 256%len(alphabet) // no letter likelier than another
	for len(b) < n {
		var r [1]byte
		if _, err := rand.Read(r[:]); err != nil {
			panic(err)
		}
		if int(r[0]) < limit {
			b = append(b, alphabet[int(r[0])%len(alphabet)])
		}
	}
	return string(b)
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

type sqlTx = sql.Tx

var errNoRows = sql.ErrNoRows
