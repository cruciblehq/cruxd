// Package server serves the agent protocol over HTTP.
//
// It routes the requests of the REST protocol of spec/agent to the agent that
// backs it, and handles enrollment, certification, and the handshake itself.
// It also holds the identity the server presents in TLS: the key and the
// certificate that names the instance, and the root and revocation list it
// checks clients against. Failures are answered with an agent error whose code
// gives the status.
package server
