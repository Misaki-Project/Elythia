package plugin

import "context"

// NoteEventsRegistration tells a plugin about local notes being created and
// deleted (#93).
//
// **知らせるだけ。** プラグインはノートの作成や削除を止めたり、中身を変えたり
// できない。呼ぶのはノートを保存した後・消した後で、呼び出し元 (投稿や削除の
// 応答) は待たない。失敗はログに残して捨てる。
//
// 知らせるのはローカルのノートだけ。届かないこと (プロセスが止まった、上限を
// 超えて捨てた、リノート元の削除に伴ってDBの外部キーで消えた、など) はあり
// うるので、数を出すプラグインは、読むときにノートがまだあるかを確かめる。
// 作成と削除の知らせは別々に走るので、同じノートでも順序は保証しない。
type NoteEventsRegistration struct {
	// Created is called after a local note is stored. May be nil.
	Created func(ctx context.Context, note NoteEvent) error

	// Deleted is called after local notes are deleted. May be nil.
	Deleted func(ctx context.Context, ids []string) error
}

// NoteEvent is a local note that was just created.
type NoteEvent struct {
	ID     string
	UserID string
	// Text is the body. 本文の無いノート (リノートなど) では空。
	Text string
	// Visibility is public, home, followers or specified.
	Visibility string
	LocalOnly  bool
	// RenoteID is the renoted note, or "".
	RenoteID string
}
