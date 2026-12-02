package agent

import (
	"context"
	"testing"

	"github.com/cruciblehq/spec/reference"
)

func TestPullTokenSentToIssuer(t *testing.T) {
	token := pullToken{issuer: reference.MustParseRegistry("https://hub.example.com"), token: "secret"}
	got, err := token.Credential(context.Background(), reference.MustParseRegistry("https://HUB.example.com:443"))
	if err != nil {
		t.Fatalf("Credential() = %v", err)
	}
	if got != "secret" {
		t.Errorf("Credential() = %q, want %q", got, "secret")
	}
}

func TestPullTokenNotSentElsewhere(t *testing.T) {
	token := pullToken{issuer: reference.MustParseRegistry("https://hub.example.com"), token: "secret"}
	got, err := token.Credential(context.Background(), reference.MustParseRegistry("https://evil.example.com"))
	if err != nil {
		t.Fatalf("Credential() = %v", err)
	}
	if got != "" {
		t.Errorf("Credential() = %q, want %q", got, "")
	}
}

func TestPullTokenZero(t *testing.T) {
	got, err := pullToken{}.Credential(context.Background(), reference.MustParseRegistry("https://hub.example.com"))
	if err != nil {
		t.Fatalf("Credential() = %v", err)
	}
	if got != "" {
		t.Errorf("Credential() = %q, want %q", got, "")
	}
}
