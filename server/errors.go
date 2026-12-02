package server

import "github.com/cruciblehq/utils-go/crex"

var (
	ErrNoEnrollment       = crex.New("no enrollment data")
	ErrAlreadyEnrolled    = crex.New("already enrolled")
	ErrInvalidIdentity    = crex.New("invalid identity state")
	ErrInvalidCertificate = crex.New("invalid agent certificate")
)
