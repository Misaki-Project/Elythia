package xmirror

import (
	"context"
	"time"
)

// 鍵アカウントになった・公開に戻ったと分かったら、fxtwitter-preview に知らせる
// (#159)。カードでも同じ人のポストを隠すため。
//
// 知らせられたかを行ごとに覚え (protected_reported)、届かなかった分は次の巡回の
// ジョブ (毎分) で送り直す。知らせている途中で状態が変わっても、食い違った行が
// 残るので、次に送り直して揃う。

const (
	// protectionReportBatch is the limit of one report (fxtwitter-preview と同じ)。
	protectionReportBatch = 500
	// protectionReportTimeout keeps a report from holding up a profile page.
	protectionReportTimeout = 5 * time.Second
)

type accountProtection struct {
	XUserID   string `json:"xUserId"`
	Protected bool   `json:"protected"`
}

// UnreportedProtection lists the accounts whose state fxtwitter-preview does
// not know yet.
func (s *store) UnreportedProtection(ctx context.Context, limit int) ([]accountProtection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT x_user_id, protected FROM xm_profile
		WHERE protected IS DISTINCT FROM protected_reported
		ORDER BY protected DESC, x_user_id LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // 読み終えたら閉じるだけ
	var out []accountProtection
	for rows.Next() {
		var a accountProtection
		if err := rows.Scan(&a.XUserID, &a.Protected); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// MarkProtectionReported records what was reported, not the current state.
func (s *store) MarkProtectionReported(ctx context.Context, reported []accountProtection) error {
	for _, protected := range []bool{true, false} {
		ids := []string{}
		for _, a := range reported {
			if a.Protected == protected {
				ids = append(ids, a.XUserID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE xm_profile SET protected_reported = $2 WHERE x_user_id = ANY($1)`, ids, protected); err != nil {
			return err
		}
	}
	return nil
}

// ReportProtection tells fxtwitter-preview which accounts are protected.
func (l lender) ReportProtection(ctx context.Context, accounts []accountProtection) error {
	return l.call(ctx, "protected-accounts", map[string]any{"accounts": accounts}, nil)
}

// reportProtection sends the states that were not reported yet. 届かなくても
// 取得は続ける (次のジョブで送り直す)。
func (p *poller) reportProtection(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, protectionReportTimeout)
	defer cancel()
	accounts, err := p.store.UnreportedProtection(ctx, protectionReportBatch)
	if err == nil && len(accounts) > 0 {
		if err = p.lender.ReportProtection(ctx, accounts); err == nil {
			err = p.store.MarkProtectionReported(ctx, accounts)
		}
	}
	if err != nil {
		p.log.Debug("x-mirror could not report protected accounts", "error", err)
	}
}
