# Webhooks

## Entrega

Los webhooks se reintentan cinco veces con backoff exponencial.

Cada entrega lleva un identificador único para deduplicar.

## Seguridad

Cada entrega se firma con HMAC usando una clave por cliente.
