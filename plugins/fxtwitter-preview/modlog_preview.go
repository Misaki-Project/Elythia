package fxtwitterpreview

import (
	"context"
	"database/sql"
	"errors"

	"github.com/elythia-network/elythia/plugin"
)

// DeletePreview reads what a delete is about to remove, for the moderation log.
//
// 消した後では読めないので、削除の前に呼ぶ。本文は全文を返してよい (本体が
// 縮めてから残す)。残っているものが無ければ nil を返す。
func (s *store) DeletePreview(ctx context.Context, postID string, snapshotID *int64) (*plugin.ModerationLogPreview, error) {
	if snapshotID != nil {
		// 1 つの版の本文。今のキャッシュのメディアがその版と同じとは限らないので、
		// 件数は分からないとする。
		var body string
		err := s.db.QueryRowContext(ctx, `
			SELECT body FROM audit_body_snapshot WHERE id = $1 AND ($2 = '' OR post_id = $2)
		`, *snapshotID, postID).Scan(&body)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &plugin.ModerationLogPreview{Text: body, MediaCount: plugin.ModerationLogMediaUnknown}, nil
	}
	entry, err := s.ReadPublic(ctx, postID)
	if err != nil {
		return nil, err
	}
	if entry != nil && entry.Post != nil {
		return &plugin.ModerationLogPreview{Text: entry.Post.Text, MediaCount: publicMediaCount(entry.Post)}, nil
	}
	// 公開用のキャッシュが無ければ、監査用の最新の本文を使う。
	var body string
	err = s.db.QueryRowContext(ctx, `
		SELECT body FROM audit_body_snapshot WHERE post_id = $1 ORDER BY observed_at DESC, id DESC LIMIT 1
	`, postID).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &plugin.ModerationLogPreview{Text: body, MediaCount: plugin.ModerationLogMediaUnknown}, nil
}

// publicMediaCount is how many photos and videos the post has. Videos は全部の
// 動画を持つ。古いキャッシュは Videos を持たず、HasVideo / Video だけのことがある。
func publicMediaCount(p *PublicPost) int {
	videos := len(p.Videos)
	if videos == 0 && (p.HasVideo || p.Video != nil) {
		videos = 1
	}
	return len(p.Images) + videos
}
