# Payvizio Go SDK

Zero third-party dependencies. Go 1.21+.

```bash
go get github.com/payvizio/payvizio-go
```

```go
package main

import (
    "context"
    "log"
    "os"

    "github.com/payvizio/payvizio-go"
)

func main() {
    pv, err := payvizio.New(payvizio.Options{APIKey: os.Getenv("PAYVIZIO_API_KEY")})
    if err != nil {
        log.Fatal(err)
    }

    ctx := context.Background()

    session, err := pv.Payments.Create(ctx, payvizio.PaymentRequest{
        OrderID:  "ord_42",
        Amount:   "1499.00",
        Currency: "INR",
    }, payvizio.WithIdempotencyKey("create-ord_42"))
    if err != nil {
        log.Fatal(err)
    }

    if err := pv.Payments.Capture(ctx, session.SessionID, "500.00"); err != nil {
        log.Fatal(err)
    }

    _, _ = pv.Refunds.Create(ctx, payvizio.RefundRequest{
        SessionID: session.SessionID,
        Amount:    "200.00",
        Reason:    "requested_by_customer",
    })

    // Webhook verification
    // ok := pv.Webhooks.Verify(rawBody, r.Header.Get("X-Payvizio-Signature"), secret)
    _ = session
}
```

Errors of type `*payvizio.Error` carry `Status`, `Code`, and a parsed `Body`.
