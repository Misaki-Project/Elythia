package xmirror

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Xのアカウントは、変えられるハンドルではなく、変わらないアカウントIDで扱う。
// ハンドルは表示と、FxTwitter のフィード(ハンドルでしか引けない)を取るときにだけ使い、
// 「最後に確かめた名前」として持つ。改名や、空いたハンドルを別の人が取ったことは、
// 取得の結果に出てくる作者のIDとハンドルの組から知る。

var errNoSuchAccount = errors.New("no such X account")

const (
	// handleLookupRefresh is how long a handle→ID answer is trusted before
	// asking FxTwitter again.
	handleLookupRefresh = 12 * time.Hour
	// handleMissingRefresh is how long "no such account" is trusted. FxTwitter
	// の名前での問い合わせは、実在するアカウントにも一時的に404を返すことがある
	// ので、「無い」は短い間だけ信じる。
	handleMissingRefresh = 10 * time.Minute
	// identityRefresh is how often a subscribed account's current handle is
	// checked by ID even when nothing looked wrong. フィードはハンドルで引くので、
	// 改名した人が何も投稿しないと、気付く手掛かりがこれしか無い。
	identityRefresh = 12 * time.Hour
)

type handleLookup struct {
	XUserID   string // 空なら、Xに無かった
	CheckedAt time.Time
}

// fresh reports whether the answer can be used without asking again.
func (l handleLookup) fresh(now time.Time) bool {
	if l.XUserID == "" {
		return now.Sub(l.CheckedAt) < handleMissingRefresh
	}
	return now.Sub(l.CheckedAt) < handleLookupRefresh
}

func (l handleLookup) answer() (string, error) {
	if l.XUserID == "" {
		return "", errNoSuchAccount
	}
	return l.XUserID, nil
}

func (s *store) HandleLookup(ctx context.Context, handle string) (*handleLookup, error) {
	var l handleLookup
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(x_user_id, ''), checked_at FROM xm_handle_lookup WHERE handle = $1`, handle).
		Scan(&l.XUserID, &l.CheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// LearnHandle records that xUserID uses handle as of now.
//
// アカウントと取得の停止の表示名を改め、同じIDの古いハンドルの対応は使う前に
// 確かめ直すよう古くする(空いた古いハンドルを、別の人が取っているかもしれない)。
// ハンドルでしか止めていなかった取得の停止には、IDを付ける。
func (s *store) LearnHandle(ctx context.Context, xUserID, handle string, now time.Time) error {
	if !userIDPattern.MatchString(xUserID) || handle == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit で確定しなかった分だけを戻す
	pair := []any{xUserID, handle}
	for _, st := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO xm_handle_lookup (handle, x_user_id, checked_at) VALUES ($2, $1, $3)
		  ON CONFLICT (handle) DO UPDATE SET x_user_id = EXCLUDED.x_user_id, checked_at = EXCLUDED.checked_at
		  WHERE xm_handle_lookup.checked_at <= EXCLUDED.checked_at`, []any{xUserID, handle, now.UTC()}},
		{`UPDATE xm_handle_lookup SET checked_at = 'epoch' WHERE x_user_id = $1 AND handle <> $2`, pair},
		{`UPDATE xm_account SET handle = $2 WHERE x_user_id = $1 AND handle <> $2`, pair},
		{`UPDATE xm_profile SET handle = $2 WHERE x_user_id = $1 AND handle <> $2`, pair},
		{`UPDATE xm_block SET handle = $2 WHERE x_user_id = $1 AND handle <> $2`, pair},
		{`UPDATE xm_block SET x_user_id = $1 WHERE x_user_id IS NULL AND handle = $2
		  AND NOT EXISTS (SELECT 1 FROM xm_block WHERE x_user_id = $1)`, pair},
	} {
		if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CurrentHandles returns the handle each account uses now, as far as known
// (改名を知ったときに LearnHandle が直す、アカウントとプロフィールのハンドル)。
// 知らない ID は返さない。
func (s *store) CurrentHandles(ctx context.Context, xUserIDs []string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ids.id, COALESCE(a.handle, p.handle)
		FROM (SELECT DISTINCT unnest($1::text[]) AS id) ids
		LEFT JOIN xm_account a ON a.x_user_id = ids.id
		LEFT JOIN xm_profile p ON p.x_user_id = ids.id AND p.payload IS NOT NULL
		WHERE COALESCE(a.handle, p.handle) IS NOT NULL
	`, xUserIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	out := map[string]string{}
	for rows.Next() {
		var id, handle string
		if err := rows.Scan(&id, &handle); err != nil {
			return nil, err
		}
		out[id] = handle
	}
	return out, rows.Err()
}

// MarkHandleMissing records that no account uses handle now.
func (s *store) MarkHandleMissing(ctx context.Context, handle string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO xm_handle_lookup (handle, x_user_id, checked_at) VALUES ($1, NULL, $2)
		ON CONFLICT (handle) DO UPDATE SET x_user_id = NULL, checked_at = EXCLUDED.checked_at
	`, handle, now.UTC())
	return err
}

func (s *store) MarkIdentityChecked(ctx context.Context, xUserID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE xm_account SET identity_checked_at = $2 WHERE x_user_id = $1`, xUserID, now.UTC())
	return err
}

// resolveHandle returns the ID of the account that uses handle now.
//
// 確かめてから handleLookupRefresh の内なら手元の答えを使い、古ければ FxTwitter に
// ハンドルでプロフィールを聞く(scope の枠を1つ使う)。聞けないとき(止まっている・
// 枠が無い・失敗した)は、古くても手元の答えを使い、それも無ければ
// errFetchUnavailable。Xに無ければ errNoSuchAccount。
func (p *poller) resolveHandle(ctx context.Context, handle, scope string, now time.Time) (string, error) {
	cached, err := p.store.HandleLookup(ctx, handle)
	if err != nil {
		return "", err
	}
	if cached != nil && cached.fresh(now) {
		return cached.answer()
	}
	stale := func() (string, error) {
		if cached != nil {
			return cached.answer()
		}
		return "", errFetchUnavailable
	}
	if !p.cfg.ExternalFetchEnabled {
		return stale()
	}
	// ハンドルで止めているもの(IDの分からない取得の停止)は、取りに行かない。
	if b, err := p.store.BlockedFor(ctx, "", handle); err != nil || b != nil {
		if err != nil {
			return "", err
		}
		return stale()
	}
	if ok, err := p.spend(ctx, scope, now); err != nil {
		return "", err
	} else if !ok {
		return stale()
	}
	got, err := p.client.Profile(ctx, handle)
	switch {
	case err == nil:
		if err := p.saveFetchedProfile(ctx, got, now); err != nil {
			return "", err
		}
		return got.ID, nil
	case p.handle429(ctx, err) != nil:
		return stale()
	case errorClass(err) == "not_found":
		// 前にこの名前のIDを知っていれば、名前での問い合わせが落ちているだけかも
		// しれないので、IDで引いて、その人がまだこの名前を使っているかを確かめる。
		if cached != nil && cached.XUserID != "" {
			id, ok, unknown, err := p.stillUses(ctx, cached.XUserID, handle, scope, now)
			if err != nil || ok {
				return id, err
			}
			if unknown {
				// IDでも確かめられなかった。名前の404だけで「無い」と決めず、取れない
				// ことにする (無いと記録すると、確かめ直すまで本当に無い扱いになる)。
				return "", errFetchUnavailable
			}
		}
		if err := p.store.MarkHandleMissing(ctx, handle, now); err != nil {
			return "", err
		}
		return "", errNoSuchAccount
	}
	p.log.Info("x-mirror could not look up a handle", "handle", handle, "class", errorClass(err))
	return stale()
}

// stillUses checks by ID whether xUserID still uses handle. 確かめられなかった
// (枠が無い・聞けなかった) ときは unknown を true にする。別のハンドルを使って
// いると分かったときだけ ok も unknown も false。
func (p *poller) stillUses(ctx context.Context, xUserID, handle, scope string, now time.Time) (id string, ok, unknown bool, err error) {
	if spent, err := p.spend(ctx, scope, now); err != nil || !spent {
		return "", false, err == nil, err
	}
	got, err := p.client.ProfileByID(ctx, xUserID)
	if err != nil {
		_ = p.handle429(ctx, err)
		return "", false, true, nil
	}
	if err := p.saveFetchedProfile(ctx, got, now); err != nil {
		return "", false, false, err
	}
	if normalizedScreenName(got.ScreenName) != handle {
		return "", false, false, nil
	}
	p.log.Info("x-mirror kept a handle that FxTwitter could not look up by name", "handle", handle, "xUserId", xUserID)
	return xUserID, true, false, nil
}

// knownID returns the ID handle was last seen with, however old. 取りに行かない。
func (p *poller) knownID(ctx context.Context, handle string) (string, error) {
	cached, err := p.store.HandleLookup(ctx, handle)
	if err != nil || cached == nil {
		return "", err
	}
	return cached.XUserID, nil
}

// refreshIdentity asks FxTwitter, by ID, which handle a subscribed account uses
// now, and updates account.Handle. アカウントのフィードの枠を1つ使う。
// アカウントが無くなっていれば、FxTwitter の not_found をそのまま返す。
func (p *poller) refreshIdentity(ctx context.Context, account *dueAccount, now time.Time) error {
	ok, err := p.store.TakeBudget(ctx, "feed", p.cfg.FeedPerHour, now)
	if err != nil {
		return err
	}
	if !ok {
		return errBudgetExceeded
	}
	got, err := p.client.ProfileByID(ctx, account.XUserID)
	if err != nil {
		if stop := p.handle429(ctx, err); stop != nil {
			return stop
		}
		return err
	}
	if err := p.saveFetchedProfile(ctx, got, now); err != nil {
		return err
	}
	if err := p.store.MarkIdentityChecked(ctx, account.XUserID, now); err != nil {
		return err
	}
	if handle := normalizedScreenName(got.ScreenName); handle != account.Handle {
		p.log.Info("x-mirror noticed a renamed account", "xUserId", account.XUserID, "from", account.Handle, "to", handle)
		account.Handle = handle
	}
	return nil
}
