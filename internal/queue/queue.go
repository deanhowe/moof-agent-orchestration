// Package queue provides a durable, fail-closed SQLite work queue.
package queue

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const (
	Queued     = "queued"
	Running    = "running"
	Cancelling = "cancelling"
	Held       = "held"
	Cancelled  = "cancelled"
	Failed     = "failed"
	Succeeded  = "succeeded"
	Review     = "review"
	Merged     = "merged"
)

type Job struct {
	ID                     int
	Lane, Prompt, State    string
	Token                  string
	Base, Candidate        string
	Result, Reason, Worker string
	ExpiresAt              time.Time
	Contract               string
}
type Outcome struct{ State, Result, Base, Candidate, Reason string }
type Store struct{ Path string }

const schema = `
CREATE TABLE IF NOT EXISTS jobs (
 id INTEGER PRIMARY KEY,
 lane TEXT NOT NULL,
 prompt TEXT NOT NULL,
 state TEXT NOT NULL,
 token TEXT,
 base TEXT NOT NULL DEFAULT '',
 candidate TEXT NOT NULL DEFAULT '',
 result TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '',
 worker TEXT,
 expires_at INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 contract TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS exclusive_lane ON jobs(lane)
 WHERE state IN ('running','cancelling','held','review');
CREATE INDEX IF NOT EXISTS next_job ON jobs(lane,state,id);
CREATE TABLE IF NOT EXISTS events (
 id INTEGER PRIMARY KEY,
 job_id INTEGER NOT NULL,
 state TEXT NOT NULL,
 detail TEXT NOT NULL DEFAULT '',
 at INTEGER NOT NULL
);`

func (s Store) open() (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.Path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: s.Path, RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func token() string {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}

func audit(tx *sql.Tx, id int, state, detail string) error {
	_, err := tx.Exec(`INSERT INTO events(job_id,state,detail,at)VALUES(?,?,?,?)`, id, state, detail, time.Now().UnixNano())
	return err
}

const columns = "id,lane,prompt,state,COALESCE(token,''),base,candidate,result,reason,COALESCE(worker,''),expires_at,COALESCE(contract,'')"

func scan(r interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var x int64
	e := r.Scan(&j.ID, &j.Lane, &j.Prompt, &j.State, &j.Token, &j.Base, &j.Candidate, &j.Result, &j.Reason, &j.Worker, &x, &j.Contract)
	if x != 0 {
		j.ExpiresAt = time.Unix(0, x).UTC()
	}
	return j, e
}

func (s Store) Add(lane, prompt string, contracts ...string) (int, error) {
	if lane == "" || prompt == "" {
		return 0, errors.New("lane and prompt are required")
	}
	db, e := s.open()
	if e != nil {
		return 0, e
	}

	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	var id int
	contract := ""
	if len(contracts) > 0 {
		contract = contracts[0]
	}
	if e = tx.QueryRow(`INSERT INTO jobs(lane,prompt,state,created_at,updated_at,contract)VALUES(?,?,?,?,?,?)RETURNING id`, lane, prompt, Queued, time.Now().UnixNano(), time.Now().UnixNano(), contract).Scan(&id); e != nil {
		return 0, e
	}
	if err := audit(tx, id, Queued, ""); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Readers never initialize a missing queue or change its schema.
func (s Store) reader() (*sql.DB, error) {
	dsn := (&url.URL{Scheme: "file", Path: s.Path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String()
	return sql.Open("sqlite", dsn)
}

func (s Store) Get(id int) (Job, error) {
	db, e := s.reader()
	if e != nil {
		return Job{}, e
	}
	defer db.Close()
	j, e := scan(db.QueryRow(`SELECT `+columns+` FROM jobs WHERE id=?`, id))
	return j, e
}

func (s Store) List() ([]Job, error) {
	db, e := s.reader()
	if e != nil {
		return nil, e
	}
	defer db.Close()
	rs, e := db.Query(`SELECT ` + columns + ` FROM jobs ORDER BY id`)
	if e != nil {
		return nil, e
	}
	defer rs.Close()
	var out []Job
	for rs.Next() {
		j, e := scan(rs)
		if e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, rs.Err()
}

func (s Store) Claim(lane, worker string, ttl time.Duration) (*Job, error) {
	if lane == "" || worker == "" || ttl <= 0 {
		return nil, errors.New("lane, worker and positive ttl are required")
	}
	db, e := s.open()
	if e != nil {
		return nil, e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var n int
	if e = tx.QueryRow(`SELECT COUNT(1)FROM jobs WHERE lane=? AND state IN('running','cancelling','held','review')`, lane).Scan(&n); e != nil {
		return nil, e
	}
	if n > 0 {
		return nil, tx.Commit()
	}
	var id int
	if e = tx.QueryRow(`SELECT id FROM jobs WHERE lane=? AND state=? ORDER BY id LIMIT 1`, lane, Queued).Scan(&id); e != nil {
		if errors.Is(e, sql.ErrNoRows) {
			return nil, tx.Commit()
		}
		return nil, e
	}
	tok := token()
	ex := time.Now().Add(ttl).UnixNano()
	if _, e = tx.Exec(`UPDATE jobs SET state=?,token=?,worker=?,expires_at=?,updated_at=?,reason='',base='',candidate='',result='' WHERE id=? AND state=?`, Running, tok, worker, ex, time.Now().UnixNano(), id, Queued); e != nil {
		return nil, e
	}
	if err := audit(tx, id, Running, worker); err != nil {
		return nil, err
	}
	j, e := scan(tx.QueryRow("SELECT "+columns+" FROM jobs WHERE id=?", id))
	if e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	return &j, nil
}

func (s Store) Owns(id int, t string) (bool, error) {
	j, e := s.Get(id)
	if e != nil {
		return false, e
	}
	return j.Token == t && (j.State == Running || j.State == Cancelling) && j.ExpiresAt.After(time.Now()), nil
}

func (s Store) Cancel(id int) (string, error) {
	db, e := s.open()
	if e != nil {
		return "", e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	var st string
	if e = tx.QueryRow(`SELECT state FROM jobs WHERE id=?`, id).Scan(&st); e != nil {
		return "", e
	}
	ns := st
	if st == Queued {
		ns = Cancelled
	} else if st == Running {
		ns = Cancelling
	}
	if ns != st {
		if _, e = tx.Exec(`UPDATE jobs SET state=?,updated_at=? WHERE id=?`, ns, time.Now().UnixNano(), id); e != nil {
			return "", e
		}
		if err := audit(tx, id, ns, ""); err != nil {
			return "", err
		}
	}
	return ns, tx.Commit()
}

func (s Store) Finish(id int, t string, o Outcome) error {
	if t == "" {
		return errors.New("missing claim token")
	}
	if o.State != Cancelled && o.State != Failed && o.State != Succeeded && o.State != Review && o.State != Held {
		return errors.New("invalid outcome state")
	}
	db, e := s.open()
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	now := time.Now().UnixNano()
	state, result, reason := o.State, o.Result, o.Reason
	var prior string
	if e = tx.QueryRow(`SELECT state FROM jobs WHERE id=? AND token=? AND expires_at>?`, id, t, now).Scan(&prior); e != nil {
		return e
	}
	if prior == Cancelling && o.State != Cancelled && o.State != Held {
		state = Held
		reason = "cancellation raced completion"
	}
	res, e := tx.Exec(`UPDATE jobs SET state=?,result=?,base=?,candidate=?,reason=?,expires_at=0,updated_at=? WHERE id=? AND token=? AND state IN('running','cancelling') AND expires_at>?`, state, result, o.Base, o.Candidate, reason, now, id, t, now)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return errors.New("claim is stale or not owned")
	}

	if err := audit(tx, id, state, reason); err != nil {
		return err
	}
	return tx.Commit()
}

func (s Store) Expire() (int, error) {
	db, e := s.open()
	if e != nil {
		return 0, e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	rs, e := tx.Query(`SELECT id FROM jobs WHERE state IN('running','cancelling') AND expires_at<=?`, time.Now().UnixNano())
	if e != nil {
		return 0, e
	}
	var ids []int
	for rs.Next() {
		var id int
		if e = rs.Scan(&id); e != nil {
			rs.Close()
			return 0, e
		}
		ids = append(ids, id)
	}
	if e = rs.Err(); e != nil {
		rs.Close()
		return 0, e
	}
	rs.Close()
	for _, id := range ids {
		if _, e = tx.Exec(`UPDATE jobs SET state=?,reason=?,updated_at=? WHERE id=?`, Held, "lease expired", time.Now().UnixNano(), id); e != nil {
			return 0, e
		}
		if err := audit(tx, id, Held, "lease expired"); err != nil {
			return 0, err
		}
	}
	if e = tx.Commit(); e != nil {
		return 0, e
	}
	return len(ids), nil
}

func (s Store) Resolve(id int, retry bool) error {
	db, e := s.open()
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var st string
	if e = tx.QueryRow(`SELECT state FROM jobs WHERE id=?`, id).Scan(&st); e != nil {
		return e
	}
	if st != Held {
		return errors.New("only held work can be reconciled")
	}
	ns, reason := Failed, "reconciled after hold"
	if retry {
		ns, reason = Queued, "reconciled for retry"
	}
	if _, e = tx.Exec(`UPDATE jobs SET state=?,token=NULL,worker=NULL,expires_at=0,reason=?,updated_at=? WHERE id=?`, ns, reason, time.Now().UnixNano(), id); e != nil {
		return e
	}

	if err := audit(tx, id, ns, reason); err != nil {
		return err
	}
	return tx.Commit()
}

func (s Store) Reject(id int) error {
	db, e := s.open()
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var st string
	if e = tx.QueryRow(`SELECT state FROM jobs WHERE id=?`, id).Scan(&st); e != nil {
		return e
	}
	if st != Review {
		return errors.New("only reviewed work can be rejected")
	}
	if _, e = tx.Exec(`UPDATE jobs SET state=?,reason=?,updated_at=? WHERE id=?`, Held, "review rejected", time.Now().UnixNano(), id); e != nil {
		return e
	}

	if err := audit(tx, id, Held, "review rejected"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s Store) MarkMerged(id int, candidate string) error {
	if candidate == "" {
		return errors.New("candidate is required")
	}
	db, e := s.open()
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var st, old string
	if e = tx.QueryRow(`SELECT state,candidate FROM jobs WHERE id=?`, id).Scan(&st, &old); e != nil {
		return e
	}
	if st != Review {
		return errors.New("only reviewed work can be merged")
	}
	if old != candidate {
		return errors.New("candidate does not match reviewed result")
	}
	if _, e = tx.Exec(`UPDATE jobs SET state=?,updated_at=? WHERE id=?`, Merged, time.Now().UnixNano(), id); e != nil {
		return e
	}

	if err := audit(tx, id, Merged, candidate); err != nil {
		return err
	}
	return tx.Commit()
}
