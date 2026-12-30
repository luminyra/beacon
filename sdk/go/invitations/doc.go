// Package invitations provides a trusted-service client for Beacon's
// app-scoped registration invitation API.
//
// The client is intended for server-side application services. It does not
// expose invitation codes to browser or mobile clients, and it does not
// depend on Ward or on an application's domain model. Keep a thin domain
// adapter at the call site so that application policy and error semantics
// remain owned by the application service.
package invitations
