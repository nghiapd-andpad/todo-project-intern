# CDC Outbox Demo

This branch demonstrates replacing the polling outbox publisher for `core-todo`
with a log-based CDC relay.

## Why only core-todo first?

`core-todo` is the clearest producer in the current assign-todo flow:

```text
core-todo transaction
  -> INSERT/UPDATE business data
  -> INSERT outbox_events row
  -> publish todo.assigned
  -> core-user notification consumer
```

The `core-user` outbox for `notification.email.requested` can use the same
pattern later. The only service-specific parts are the MySQL connection, the
RabbitMQ exchange, and the Debezium `table.include.list`.

## Old Flow

```text
OutboxPublisherJob
  -> poll outbox_events where status is PENDING/FAILED
  -> publish RabbitMQ
  -> mark outbox_events as PUBLISHED
```

This is the polling publisher pattern. It is simple and reliable, but it keeps
querying the database even when there is no event.

## CDC Flow

```text
MySQL binlog
  -> Debezium Server watches todo_db.outbox_events
  -> HTTP POST to core-todo cdc-relay
  -> cdc-relay publishes RabbitMQ
  -> cdc-relay marks outbox_events as PUBLISHED
```

The business transaction is unchanged. We still use transactional outbox. CDC
only replaces the relay mechanism that moves outbox rows to RabbitMQ.

## Run Locally

Start MySQL/RabbitMQ/Debezium:

```sh
make core-todo-cdc-up
```

Apply DB schema as usual if the database is fresh:

```sh
make core-todo-ridgepole-apply
```

Run the CDC relay:

```sh
make run-core-todo-cdc-relay
```

Run the worker without the polling outbox publisher:

```sh
make run-core-worker-cdc
```

Run the API/server and trigger assign-todo. When `core-todo` inserts an
`outbox_events` row, Debezium should POST the binlog event to:

```text
POST http://host.docker.internal:50061/cdc/outbox
```

The relay then publishes to RabbitMQ and marks that outbox row as `PUBLISHED`.

## Important Notes

- `OUTBOX_PUBLISHER_ENABLED=false` disables only the polling outbox publisher.
- The transaction/outbox write stays in application code.
- Debezium reads MySQL binlog, so MySQL needs `log_bin`, `binlog_format=ROW`,
  and a replication user.
- The relay intentionally accepts both raw Debezium events and simplified
  `after` payloads to keep the demo easy to inspect.
