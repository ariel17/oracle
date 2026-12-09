---
title: Payments events
status: draft
---

# Payments events

<!-- reviewers: see the RFC thread -->

This spec defines how payment events flow between services. It replaces the nightly batch.

## Delivery

Events are delivered at-least-once. Consumers must be idempotent, e.g. by storing the event id.
The broker keeps events for 7 days (approx. 1.5 GB per day).

- Producers publish to `payments.v2`.
- Consumers ack after commit.
  If the commit fails, they nack and retry.
    - Retries use exponential backoff.
- Dead letters go to `payments.v2.dlq`.

| Field | Type | Notes |
| --- | --- | --- |
| id | uuid | Idempotency key |
| amount | decimal | In minor units |

```go
func handle(e Event) error {
	if seen(e.ID) { return nil }
	return apply(e)
}
```

> Exactly-once was discussed and discarded. See the review thread.

## Seguridad

¿Por qué firmamos los eventos? Para que un consumidor no acepte eventos falsos. La firma usa HMAC-SHA256 v2.1, p. ej. con la clave rotada cada 30 días.

Alternate heading
=================

Plain text under a setext heading.

***

1. First step.
2) Second step.
