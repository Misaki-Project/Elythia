package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

type plainRequest struct{ Request }

type callerRequest struct {
	Request
	name string
	ok   bool
}

func (r callerRequest) InternalCaller() (string, bool) { return r.name, r.ok }

func (plainRequest) Context() context.Context { return context.Background() }

func TestInternalCaller(t *testing.T) {
	name, ok := InternalCaller(plainRequest{})
	assert.False(t, ok, "hosts without the extension report no caller")
	assert.Empty(t, name)

	name, ok = InternalCaller(callerRequest{name: "x-mirror", ok: true})
	assert.True(t, ok)
	assert.Equal(t, "x-mirror", name)

	_, ok = InternalCaller(callerRequest{name: "ignored", ok: false})
	assert.False(t, ok, "the host's ok flag is passed through")
}
