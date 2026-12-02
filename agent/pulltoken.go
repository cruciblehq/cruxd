package agent

import (
	"context"

	"github.com/cruciblehq/spec/reference"
)

// Token for pulling services, with the registry that issued it.
//
// The zero value has no token.
type pullToken struct {
	issuer reference.Registry // Registry that issued the token, the only one it is sent to.
	token  string             // Token sent to the issuer.
}

// Returns the token when registry is its issuer, and no credential otherwise.
func (t pullToken) Credential(_ context.Context, registry reference.Registry) (string, error) {
	if registry != t.issuer {
		return "", nil
	}
	return t.token, nil
}
