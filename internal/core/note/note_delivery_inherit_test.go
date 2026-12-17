package note_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elythia-network/elythia/internal/core/note"
	"github.com/elythia-network/elythia/internal/model"
)

type inheritCall struct {
	noteID, userID, replyID, quoteID string
	ctx                              context.Context
	stored                           bool
}

// recordingInheritor records the calls the create service makes (#160).
type recordingInheritor struct {
	notes map[string]*model.Note
	calls []inheritCall
	err   error
}

func (r *recordingInheritor) Inherit(ctx context.Context, noteID, userID, replyID, quoteID string) error {
	_, stored := r.notes[noteID]
	r.calls = append(r.calls, inheritCall{noteID: noteID, userID: userID, replyID: replyID, quoteID: quoteID, ctx: ctx, stored: stored})
	return r.err
}

type ctxKey struct{}

// A local reply or quote hands the note it refers to, to the plugins, before
// the note is stored (#160).
func TestCreateService_NoteDeliveryInherit(t *testing.T) {
	local := &model.User{ID: "user1", Username: "alice"}
	tests := []struct {
		name      string
		in        func() note.CreateInput
		wantReply string
		wantQuote string
		wantCall  bool
	}{
		{name: "plain note", in: func() note.CreateInput {
			return note.CreateInput{User: local, Text: strp("hi")}
		}},
		{name: "reply", wantCall: true, wantReply: "parent", in: func() note.CreateInput {
			return note.CreateInput{User: local, Text: strp("hi"), ReplyID: strp("parent")}
		}},
		{name: "quote", wantCall: true, wantQuote: "parent", in: func() note.CreateInput {
			return note.CreateInput{User: local, Text: strp("hi"), RenoteID: strp("parent")}
		}},
		{name: "quote with only a cw", wantCall: true, wantQuote: "parent", in: func() note.CreateInput {
			return note.CreateInput{User: local, CW: strp("cw"), RenoteID: strp("parent")}
		}},
		{name: "quote with only a poll", wantCall: true, wantQuote: "parent", in: func() note.CreateInput {
			return note.CreateInput{User: local, RenoteID: strp("parent"), Poll: &note.PollInput{Choices: []string{"a", "b"}}}
		}},
		{name: "pure renote", in: func() note.CreateInput {
			return note.CreateInput{User: local, RenoteID: strp("parent")}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, noteRepo, _ := newCreateService(t)
			noteRepo.Notes["parent"] = &model.Note{ID: "parent", UserID: "user2", Visibility: model.NoteVisibilityPublic}
			rec := &recordingInheritor{notes: noteRepo.Notes}
			svc.SetNoteDeliveryInheritor(rec)
			in := tt.in()
			in.Visibility = model.NoteVisibilityPublic
			ctx := context.WithValue(context.Background(), ctxKey{}, "req")
			in.Context = ctx

			created, err := svc.Create(in)
			require.NoError(t, err)
			if !tt.wantCall {
				assert.Empty(t, rec.calls)
				return
			}
			require.Len(t, rec.calls, 1)
			got := rec.calls[0]
			assert.Equal(t, created.ID, got.noteID)
			assert.Equal(t, "user1", got.userID)
			assert.Equal(t, tt.wantReply, got.replyID)
			assert.Equal(t, tt.wantQuote, got.quoteID)
			assert.False(t, got.stored, "the note must not be stored yet")
			assert.Equal(t, "req", got.ctx.Value(ctxKey{}), "the request's context reaches the plugin")
		})
	}
}

// A reply that is also a quote hands both notes.
func TestCreateService_NoteDeliveryInherit_ReplyAndQuote(t *testing.T) {
	svc, noteRepo, _ := newCreateService(t)
	noteRepo.Notes["r"] = &model.Note{ID: "r", UserID: "user2", Visibility: model.NoteVisibilityPublic}
	noteRepo.Notes["q"] = &model.Note{ID: "q", UserID: "user2", Visibility: model.NoteVisibilityPublic}
	rec := &recordingInheritor{notes: noteRepo.Notes}
	svc.SetNoteDeliveryInheritor(rec)
	_, err := svc.Create(note.CreateInput{User: &model.User{ID: "user1", Username: "alice"}, Visibility: model.NoteVisibilityPublic, ReplyID: strp("r"), RenoteID: strp("q")})
	require.NoError(t, err)
	require.Len(t, rec.calls, 1)
	assert.Equal(t, "r", rec.calls[0].replyID)
	assert.Equal(t, "q", rec.calls[0].quoteID)
	assert.Nil(t, rec.calls[0].ctx.Value(ctxKey{}), "no context given means context.Background()")
}

// A failing plugin keeps the reply from being created: posting it without the
// narrowing would reach the hosts the replied note left out.
func TestCreateService_NoteDeliveryInherit_ErrorAborts(t *testing.T) {
	svc, noteRepo, _ := newCreateService(t)
	noteRepo.Notes["parent"] = &model.Note{ID: "parent", UserID: "user2", Visibility: model.NoteVisibilityPublic}
	errDown := errors.New("plugin down")
	svc.SetNoteDeliveryInheritor(&recordingInheritor{notes: noteRepo.Notes, err: errDown})
	created, err := svc.Create(note.CreateInput{User: &model.User{ID: "user1", Username: "alice"}, Text: strp("hi"), Visibility: model.NoteVisibilityPublic, ReplyID: strp("parent")})
	require.ErrorIs(t, err, errDown)
	assert.Nil(t, created)
	assert.Len(t, noteRepo.Notes, 1, "only the parent is stored")
}

// Notes of remote users come in over ActivityPub and are never delivered by
// this server, so the plugins are not asked.
func TestCreateService_NoteDeliveryInherit_RemoteUser(t *testing.T) {
	svc, noteRepo, _ := newCreateService(t)
	noteRepo.Notes["parent"] = &model.Note{ID: "parent", UserID: "user2", Visibility: model.NoteVisibilityPublic}
	rec := &recordingInheritor{notes: noteRepo.Notes}
	svc.SetNoteDeliveryInheritor(rec)
	_, err := svc.Create(note.CreateInput{User: &model.User{ID: "remote1", Username: "bob", Host: strp("remote.example")}, Text: strp("hi"), Visibility: model.NoteVisibilityPublic, ReplyID: strp("parent")})
	require.NoError(t, err)
	assert.Empty(t, rec.calls)
}
