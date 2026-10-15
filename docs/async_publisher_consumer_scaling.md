# Async Publisher / Consumer Scaling

## Luồng hiện tại

- Business transaction
- Transactional Outbox
- Database polling
- RabbitMQ
- Competing Consumers
- Manual ACK / NACK
- At-least-once delivery
- Idempotent Consumer

## Outbox Publisher

### Kỹ thuật đang áp dụng

- Cron polling
- Batch claim
- `SELECT FOR UPDATE`
- `SKIP LOCKED`
- Status: `PENDING`
- Status: `PROCESSING`
- Status: `PUBLISHED`
- Status: `FAILED`
- Status: `DEAD`
- Retry count
- Stuck event recovery
- Publish timeout
- Persistent message
- Publisher Confirm

### Cách xử lý hiện tại

- Poll database theo lịch
- Claim nhiều outbox events
- Mark `PROCESSING`
- Publish từng event tuần tự
- Chờ confirm từng event
- Mark `PUBLISHED` / `FAILED` / `DEAD`

### Scale hiện tại

- Scale ngang: nhiều worker instances
- Chống claim trùng: `SKIP LOCKED`
- Scale dọc: chưa có publisher goroutine pool
- Publish trong một batch: tuần tự

### Hướng cải tiến

- Bounded publisher worker pool
- AMQP channel riêng cho mỗi publisher worker
- Parallel publish
- Async publisher confirms
- Batch status update
- Prevent overlapping cron runs
- Outbox backlog metrics

## Notification Consumer

### Kỹ thuật đang áp dụng

- RabbitMQ push delivery
- Durable queue
- Prefetch / QoS
- Go deliveries channel
- Fixed goroutine worker pool
- Competing Consumers
- Manual ACK
- Manual NACK
- Requeue
- Payload validation
- Idempotency
- `processed_events`
- Database transaction

### Cách xử lý hiện tại

- Subscribe `todo.notification.queue`
- RabbitMQ push message
- Deliveries channel phân phối message
- N goroutine workers
- Một worker xử lý một message
- Query assignee
- Insert `processed_events`
- Insert `notifications`
- Insert `outbox_events`
- Commit transaction
- ACK sau commit
- NACK khi lỗi tạm thời

### Scale hiện tại

- Scale dọc: tăng số goroutine workers
- Scale ngang: tăng `core-user-worker` instances
- RabbitMQ fair dispatch
- Giới hạn inflight bằng prefetch
- Batch processing: chưa có
- Adaptive worker pool: chưa có

### Hướng cải tiến

- Bounded adaptive worker pool
- Dynamic concurrency
- Prefetch theo concurrency
- Micro-batching
- Batch user lookup
- Bulk insert
- Queue depth metrics
- Oldest message age
- Processing latency
- Database latency guardrail

## Email Consumer

### Kỹ thuật đang áp dụng

- RabbitMQ push delivery
- Prefetch / QoS
- Fixed goroutine worker pool
- Manual ACK / NACK
- Idempotency
- SMTP side effect
- Competing Consumers

### Scale hiện tại

- Scale dọc: tăng email goroutine workers
- Scale ngang: tăng `core-user-worker` instances
- Batch processing: chưa có
- Rate limiting: chưa có

### Hướng cải tiến

- Bounded concurrency
- SMTP connection reuse
- Rate limiter
- Timeout
- Exponential backoff
- Circuit breaker
- Retry queue
- Dead-letter queue

## So sánh scaling

| Cách | Mục tiêu | Phù hợp |
|---|---|---|
| Tăng goroutine | Tăng concurrency trong một instance | I/O-bound, spike ngắn |
| Tăng consumer instance | Tăng CPU, RAM, HA | Backlog lớn, spike kéo dài |
| Micro-batching | Giảm DB round-trip | DB-bound workload |
| Tăng prefetch | Tăng số message inflight | Worker còn capacity |
| Rate limiting | Bảo vệ downstream | SMTP, API, database giới hạn |
| Queue partitioning | Tăng trần throughput queue | Queue đơn trở thành bottleneck |

## Guardrails

- Bounded concurrency
- Maximum worker count
- Database connection pool
- CPU / memory
- Queue depth
- Oldest message age
- Unacked messages
- Processing rate
- Error rate
- Retry rate
- Downstream latency
- Graceful shutdown
- Idempotency
- Retry queue
- Dead-letter queue

## Kết luận hiện tại

- Publisher: batch claim, sequential publish
- Notification Consumer: concurrent per-message processing
- Email Consumer: concurrent per-message processing
- Horizontal scale: competing consumer instances
- Vertical scale: fixed goroutine worker pools
- Chưa có: adaptive concurrency
- Chưa có: consumer micro-batching
- Chưa có: publisher worker pool
- Chưa có: retry queue / DLQ
