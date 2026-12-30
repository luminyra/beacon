# Beacon invitation SDK

`github.com/luminyra/beacon/sdk/invitations` is the trusted-service Go client
for Beacon's app-scoped registration invitation API.

The package is compatible with Beacon v0.4 and later. It follows the
`POST /internal/v1/apps/{app}/invitations/{action}` contract and requires Go
1.27 or later, matching the Beacon module.

The client keeps admission and service credentials separate. Admission
operations are `Reserve`, `Confirm` and `Release`. Service operations are
`Issue`, `Check`, `Redeemed`, `Revoke` and `RevokeAll`. Credentials are sent
only in the `Authorization` header and are never included in URLs or errors.

```go
client, err := invitations.New(invitations.Config{
    BaseURL:      "https://beacon.internal.example",
    App:          "aha",
    ServiceKey:   serviceKey,
    AdmissionKey: admissionKey,
})
reservation, err := client.Reserve(ctx, code, requestID)
```

## Operations

| Credential | Operations | Purpose |
| --- | --- | --- |
| `ServiceKey` | `Issue`, `List`, `Check`, `Redeemed`, `Revoke`, `RevokeAll` | Application-service management and lookup |
| `AdmissionKey` | `Reserve`, `Confirm`, `Release` | Registration admission and reservation lifecycle |

`requestID` must be stable for one signup attempt. A successful reservation
must be confirmed with the Ward user ID after account creation. Release only
an unconfirmed reservation. Beacon makes these operations idempotent where
the server-side contract permits retries.

The constructor accepts HTTPS endpoints. HTTP is accepted only for loopback
development endpoints. The default client has a five-second timeout and does
not follow redirects.

## Errors

The package exposes sentinel errors for the transport contract. Use
`errors.Is` to inspect `ErrUnauthorized`, `ErrForbidden`, `ErrInvalid`,
`ErrConflict`, `ErrUnknown` and `ErrUnavailable`. Request construction and
malformed successful responses are returned as wrapped errors. Credentials are
never included in returned errors.

The package intentionally contains no Ward or AHA dependencies. A business
service can wrap this client behind its own domain port while retaining the
SDK's transport, authentication and error mapping.
