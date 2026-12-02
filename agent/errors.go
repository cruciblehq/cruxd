package agent

import "github.com/cruciblehq/utils-go/crex"

var (
	ErrUnavailable   = crex.New("containerd is unavailable")
	ErrImport        = crex.New("image import failed")
	ErrMissingImage  = crex.New("missing image")
	ErrContainer     = crex.New("container operation failed")
	ErrInvalidUserID = crex.New("invalid user or group ID")
	ErrBlueprint     = crex.New("blueprint operation failed")
	ErrPull          = crex.New("pull failed")
)
