package remotenotes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/elythia-network/elythia/plugin"
)

const migrationSQL = `
CREATE TABLE runs (
	id          bigserial PRIMARY KEY,
	prune       boolean NOT NULL,
	started_at  timestamptz NOT NULL DEFAULT now(),
	touched_at  timestamptz NOT NULL DEFAULT now(),
	finished_at timestamptz,
	cursor_user text NOT NULL DEFAULT '',
	cursor_note text NOT NULL DEFAULT '',
	deleted     bigint NOT NULL DEFAULT 0,
	renotes     bigint NOT NULL DEFAULT 0,
	skipped     bigint NOT NULL DEFAULT 0,
	error       text NOT NULL DEFAULT ''
);
CREATE TABLE authors (
	user_id  varchar(32) PRIMARY KEY,
	username text NOT NULL,
	host     text NOT NULL,
	notes    integer NOT NULL,
	run_id   bigint NOT NULL
);
CREATE INDEX authors_notes ON authors (notes DESC, user_id);
`

const (
	// staleAfter is how long a run may go without progress before a new one
	// replaces it (途中でプロセスが落ちて、続きのジョブが無くなったとき)。
	staleAfter = time.Hour
	// keepRuns is how many runs to keep.
	keepRuns = 60
)

// errSuperseded means the run is over or a newer one has started.
var errSuperseded = errors.New("remote-notes: the run is over")

type store struct{ db *sql.DB }

// run is one pass over the remote users.
type run struct {
	ID         int64
	Prune      bool
	CursorUser string
	CursorNote string
}

// begin creates a run and returns its ID, or 0 when one is in progress.
//
// 1日1回の整理は、進行中の「数えるだけ」の実行を置き換える。待つと、その日の整理が
// 抜けてしまう。
func (s *store) begin(ctx context.Context, prune bool) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // commit 済みなら何もしない
	if _, err := tx.ExecContext(ctx, `LOCK TABLE runs IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return 0, err
	}
	var busy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM runs WHERE id = (SELECT max(id) FROM runs)
		AND finished_at IS NULL AND touched_at > now() - make_interval(secs => $1) AND (prune OR NOT $2))`,
		staleAfter.Seconds(), prune).Scan(&busy); err != nil || busy {
		return 0, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO runs (prune) VALUES ($1) RETURNING id`, prune).Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM runs WHERE id <= $1`, id-keepRuns); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// cancel drops a run whose first job could not be queued.
func (s *store) cancel(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM runs WHERE id = $1`, id)
	return err
}

// load reads a run that is still in progress.
func (s *store) load(ctx context.Context, id int64) (run, error) {
	r := run{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT prune, cursor_user, cursor_note FROM runs
		WHERE id = $1 AND finished_at IS NULL AND id = (SELECT max(id) FROM runs)`, id).
		Scan(&r.Prune, &r.CursorUser, &r.CursorNote)
	if errors.Is(err, sql.ErrNoRows) {
		return r, errSuperseded
	}
	return r, err
}

// progress is what one step adds to a run.
type progress struct {
	Deleted, Renotes, Skipped int
}

// advance saves the position of r and adds p. 新しい実行に置き換えられていれば
// errSuperseded を返すので、古い実行はそこで止まる。
func (s *store) advance(ctx context.Context, r run, p progress) error {
	return s.updateRun(ctx, `UPDATE runs SET cursor_user = $2, cursor_note = $3, deleted = deleted + $4,
		renotes = renotes + $5, skipped = skipped + $6, touched_at = now(), error = ''
		WHERE id = $1 AND finished_at IS NULL AND id = (SELECT max(id) FROM runs)`,
		r.ID, r.CursorUser, r.CursorNote, p.Deleted, p.Renotes, p.Skipped)
}

func (s *store) updateRun(ctx context.Context, query string, args ...any) error {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	return errSuperseded
}

// fail records why the last step failed. 続きのジョブが成功すれば advance が消す。
func (s *store) fail(ctx context.Context, id int64, cause error) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET error = $2 WHERE id = $1`, id, cause.Error())
	return err
}

// finish closes the run and drops the users it did not count (消えた利用者と、
// ノートが1件も残っていない利用者)。
func (s *store) finish(ctx context.Context, id int64) error {
	if err := s.updateRun(ctx, `UPDATE runs SET finished_at = now(), touched_at = now(), error = ''
		WHERE id = $1 AND finished_at IS NULL AND id = (SELECT max(id) FROM runs)`, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM authors WHERE run_id < $1`, id)
	return err
}

// author is one row of the ranking.
type author struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Host     string `json:"host"`
	Notes    int    `json:"notes"`
}

func (s *store) saveAuthors(ctx context.Context, runID int64, list []plugin.RemoteNoteAuthor) error {
	rows := make([]author, 0, len(list))
	for _, a := range list {
		if a.Notes > 0 {
			rows = append(rows, author(a))
		}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO authors (user_id, username, host, notes, run_id)
		SELECT "userId", username, host, notes, $2 FROM jsonb_to_recordset($1::jsonb)
			AS r("userId" text, username text, host text, notes integer)
		ON CONFLICT (user_id) DO UPDATE SET username = EXCLUDED.username, host = EXCLUDED.host,
			notes = EXCLUDED.notes, run_id = EXCLUDED.run_id`, string(raw), runID)
	return err
}

// setNotes corrects the count of a user after a deletion.
func (s *store) setNotes(ctx context.Context, userID string, notes int) error {
	query := `UPDATE authors SET notes = $2 WHERE user_id = $1`
	if notes <= 0 {
		query = `DELETE FROM authors WHERE user_id = $1 AND $2 <= 0`
	}
	_, err := s.db.ExecContext(ctx, query, userID, notes)
	return err
}

func (s *store) ranking(ctx context.Context, offset, limit int) ([]author, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, username, host, notes FROM authors
		ORDER BY notes DESC, user_id OFFSET $1 LIMIT $2`, offset, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えている
	out := []author{}
	for rows.Next() {
		var a author
		if err := rows.Scan(&a.UserID, &a.Username, &a.Host, &a.Notes); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// runStatus is a run as the admin page shows it.
type runStatus struct {
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Deleted    int64      `json:"deleted"`
	Renotes    int64      `json:"renotes"`
	Skipped    int64      `json:"skipped"`
	Error      string     `json:"error"`
	// Running reports that the run is making progress.
	Running bool `json:"running"`
}

type status struct {
	// CountedAt is when the last run finished.
	CountedAt *time.Time `json:"countedAt"`
	Users     int64      `json:"users"`
	Notes     int64      `json:"notes"`
	// Latest is the newest run, and Prune the newest daily one.
	Latest *runStatus `json:"latest"`
	Prune  *runStatus `json:"prune"`
}

func (s *store) status(ctx context.Context) (status, error) {
	var st status
	if err := s.db.QueryRowContext(ctx, `SELECT (SELECT max(finished_at) FROM runs), count(*), coalesce(sum(notes), 0) FROM authors`).
		Scan(&st.CountedAt, &st.Users, &st.Notes); err != nil {
		return st, err
	}
	var err error
	if st.Latest, err = s.lastRun(ctx, false); err != nil {
		return st, err
	}
	st.Prune, err = s.lastRun(ctx, true)
	return st, err
}

func (s *store) lastRun(ctx context.Context, pruneOnly bool) (*runStatus, error) {
	var r runStatus
	err := s.db.QueryRowContext(ctx, `SELECT started_at, finished_at, deleted, renotes, skipped, error,
			finished_at IS NULL AND id = (SELECT max(id) FROM runs) AND touched_at > now() - make_interval(secs => $2)
		FROM runs WHERE prune OR NOT $1 ORDER BY id DESC LIMIT 1`, pruneOnly, staleAfter.Seconds()).
		Scan(&r.StartedAt, &r.FinishedAt, &r.Deleted, &r.Renotes, &r.Skipped, &r.Error, &r.Running)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}
