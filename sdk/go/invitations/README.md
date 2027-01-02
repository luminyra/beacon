# Beacon invitation SDK

`github.com/luminyra/beacon/sdk/go/invitations` is the trusted-service Go client
for Beacon's app-scoped registration invitation API.

See [the Go SDK](../README.md) for local installation. This package follows the
`POST /internal/v1/apps/{app}/invitations/{action}` contract and requires Go
1.27 or later, matching the Beacon module.

The client keeps admission and service credentials separate. Admission
operations are `Reserve`, `Confirm` and `Release`. Service operations are
`Issue`, `List`, `ListWithFilter`, `Invitees`, `Import`, `Check`, `Redeemed`, `Revoke` and `RevokeAll`. Credentials are sent
only in the `Authorization` header and are never included in URLs or errors.

```go
client, err := invitations.New(invitations.Config{
    BaseURL:      "https://beacon.internal.example",
    App:          "aha",
    AdmissionKey: admissionKey,
})
if err != nil { return err }
reservation, err := client.Reserve(ctx, code, requestID)
if err != nil { return err }
// Create the Ward account and obtain its user ID before confirming.
return client.Confirm(ctx, reservation.ReservationID, userID)
```

## Operations

| Credential | Operations | Purpose |
| --- | --- | --- |
| `ServiceKey` | `Issue`, `List`, `ListWithFilter`, `Invitees`, `Import`, `Check`, `Redeemed`, `Revoke`, `RevokeAll` | Application-service management and lookup |
| `AdmissionKey` | `Reserve`, `Confirm`, `Release` | Registration admission and reservation lifecycle |

`requestID` must be stable for one signup attempt. A successful reservation
must be confirmed with the Ward user ID after account creation. Release only
an unconfirmed reservation. Beacon makes these operations idempotent where
the server-side contract permits retries.

Supply at least one credential. Missing credentials fail locally with
`ErrMissingCredential`. Use `ListWithFilter` to narrow an inviter's pages by
`BatchID` and pass back each `NextCursor`. Use `Import` with an existing code
hash, hint, timestamps and confirmed redemptions during migration. Keep
plaintext codes out of logs.

The constructor accepts HTTPS endpoints. HTTP is accepted only for loopback
development endpoints. The default client has a five-second timeout and does
not follow redirects. Injected `*http.Client` values are copied with redirects
disabled. Other `HTTPDoer` implementations must enforce their own redirect and timeout policy.

## Errors

The package exposes sentinel errors for the transport contract. Use
`errors.Is` to inspect `ErrUnauthorized`, `ErrForbidden`, `ErrInvalid`,
`ErrConflict`, `ErrUnknown` and `ErrUnavailable`. Invalid JSON objects or
successful responses larger than 1 MiB return `ErrResponse`. The SDK
does not include response bodies in errors.

The package intentionally contains no Ward or AHA dependencies. A business
service can wrap this client behind its own domain port while retaining the
SDK's transport, authentication and error mapping.
