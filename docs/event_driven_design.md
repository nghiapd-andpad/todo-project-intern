# Event Driven Flow

## Flow
AssignTodo API (core-todo)
      |
      v
TodoUpdater
      |
      |-- UPDATE todos.assignee_id
      |-- INSERT outbox_events
      |   event_name = todo.assigned
      |   routing_key = todo.assigned
      |   status = PENDING
      v
DB Transaction Commit

Outbox Publisher Worker (core-todo)
      |
      |-- SELECT PENDING / FAILED / stuck PROCESSING events
      |-- SELECT FOR UPDATE SKIP LOCKED
      |-- UPDATE status = PROCESSING
      |-- Publish to RabbitMQ
      |-- UPDATE status = PUBLISHED / FAILED / DEAD
      v
RabbitMQ Exchange: todo.events
      |
      | routing_key = todo.assigned
      v
RabbitMQ Queue: todo.notification.queue (binding)
      |
      v
NotificationConsumer nhận todo.assigned (core-user)
    │
    ├── INSERT notifications (DB)
    │
    └── INSERT outbox_events (notification.email.requested)
              │
              ▼
    OutboxPublisherJob (core-user worker)
              │
              ▼
    user.events exchange
              │
              ▼
    email.queue
              │
              ▼
    EmailConsumer → SMTP
              |-- ACK message
              v
RabbitMQ deletes message

## Architecture

### Current Architecture

#### Current flow

```mermaid
flowchart TD
    A[Client / BFF]
    A --> B[core-todo UpdateTodo API]
    B --> C[TodoUpdater]

    subgraph T1[core-todo DB transaction]
        D[Update todos.assignee_id]
        E[Insert outbox_events row<br/>event=todo.assigned<br/>status=PENDING]
    end

    C --> D --> E --> F[Commit transaction]
    F --> G[(core-todo MySQL<br/>todos + outbox_events)]

    subgraph P1[core-todo Polling Publisher]
        H[Poll outbox_events]
        I[Find rows<br/>PENDING / FAILED / stuck PROCESSING]
        J[Claim rows<br/>SELECT FOR UPDATE SKIP LOCKED]
        K[Mark PROCESSING]
        L[Publish to RabbitMQ]
        M[Mark PUBLISHED / FAILED / DEAD]
    end

    G --> H --> I --> J --> K --> L --> M

    L --> N[RabbitMQ exchange<br/>todo.events]
    N -->|todo.assigned| O[RabbitMQ queue<br/>todo.notification.queue]

    subgraph C1[core-user Notification Consumer]
        P[Consume todo.assigned]
        Q[Begin DB transaction]
        R[Insert notifications]
        S[Insert processed_events<br/>idempotency]
        T[Insert outbox_events row<br/>event=notification.email.requested<br/>status=PENDING]
        U[Commit transaction]
    end

    O --> P --> Q --> R --> S --> T --> U
    U --> V[(core-user MySQL<br/>notifications + processed_events + outbox_events)]

    subgraph P2[core-user Polling Publisher]
        W[Poll outbox_events]
        X[Find PENDING / FAILED / stuck PROCESSING]
        Y[Claim and mark PROCESSING]
        Z[Publish to RabbitMQ]
        AA[Mark PUBLISHED / FAILED / DEAD]
    end

    V --> W --> X --> Y --> Z --> AA
    Z --> AB[RabbitMQ exchange<br/>user.events]
    AB -->|notification.email.requested| AC[RabbitMQ queue<br/>email.queue]

    AC --> AD[EmailConsumer]
    AD --> AE[SMTP / log fallback]
    AD --> AF[ACK message]
```


#### Why the database becomes the bottleneck

Trong kiến trúc hiện tại, database không chỉ lưu business data. Nó còn đang tham gia điều phối vòng đời của message trong bảng `outbox_events`.

Ở `core-todo`, sau khi `AssignTodo API` commit transaction, event `todo.assigned` chưa đi thẳng vào RabbitMQ. Event nằm trong MySQL với `status=PENDING`, sau đó `Outbox Publisher` phải liên tục poll bảng này để tìm event có thể xử lý.

Mỗi publisher instance đều chạy cùng một pattern:

- Tìm event có `status=PENDING`, `status=FAILED`, hoặc `status=PROCESSING` nhưng bị stuck.
- Dùng `SELECT FOR UPDATE SKIP LOCKED` để claim row.
- Update row sang `PROCESSING`.
- Publish event sang RabbitMQ.
- Update lại row sang `PUBLISHED`, `FAILED`, hoặc `DEAD`.

Điểm nghẽn nằm ở chỗ: khi scale `Outbox Publisher` lên nhiều instance, tất cả instance vẫn cùng đập vào một bảng `outbox_events`, cùng đọc theo index `status/created_at`, cùng tranh lock trên các row/page nóng, và cùng update status liên tục. Vì vậy việc tăng số worker không làm throughput tăng tuyến tính; nó có thể chỉ làm tăng lock contention, DB I/O, index pressure và latency.

Nói cách khác, RabbitMQ có tồn tại trong hệ thống, nhưng ở đoạn `DB -> Outbox Publisher -> RabbitMQ`, database vẫn đang đóng vai trò như một message queue coordinator. Nó giữ backlog, trạng thái xử lý, retry state, stuck detection và dead state. Đây là lý do mentor nói hệ thống hiện tại chưa thật sự autoscale tốt: bottleneck nằm trước RabbitMQ, tại outbox polling layer.

Pattern này còn lặp lại ở `core-user`: `NotificationConsumer` tạo `notification.email.requested` trong `core-user outbox_events`, rồi `core-user OutboxPublisherJob` lại poll/lock/update bảng outbox để publish sang `user.events`. Vì vậy khi traffic tăng, cả `core-todo MySQL` và `core-user MySQL` đều có nguy cơ trở thành bottleneck của async pipeline.

Tóm lại, vấn đề không phải là "có lưu outbox trong DB" là sai. Transactional outbox vẫn đúng vì nó đảm bảo atomicity giữa business write và event record. Vấn đề là hot path hiện tại dùng DB để điều phối message delivery ở tần suất cao. DB nên record fact một cách atomic; broker nên coordinate async work.

### Database-centric Async

```mermaid
flowchart TD
    A[AssignTodo API]
    A --> B[TodoUpdater]

    subgraph T1[Single DB transaction]
        C[Update todos.assignee_id]
        D[Insert job row<br/>status=PENDING<br/>payload=assign todo data]
    end

    B --> C --> D --> E[Commit transaction]
    E --> F[(Application DB<br/>business data + job table)]

    F --> G[Job table columns<br/>status, retry_count, retry_at<br/>last_error, created_at<br/>updated_at or locked_until]

    subgraph P1[Polling Workers]
        K[Poll job table]
        L[Find claimable jobs<br/>PENDING / FAILED / expired PROCESSING]
        M[Claim jobs<br/>SELECT FOR UPDATE SKIP LOCKED]
        N[Mark PROCESSING]
    end

    G --> K --> L --> M --> N

    subgraph W1[Worker replicas]
        O[Worker 1]
        P[Worker 2]
        R[Worker N]
    end

    N --> O
    N --> P
    N --> R

    O --> S[Process side effects<br/>create notification / send email]
    P --> S
    R --> S

    S -->|success| T[Mark DONE]
    S -->|temporary failure| U[Mark FAILED<br/>set retry_at + last_error]
    S -->|max retry exceeded| V[Mark DEAD]
```

### Architecture 3

```mermaid
flowchart TD
    A[AssignTodo API]
    A --> B[TodoUpdater]

    subgraph T1[core-todo DB transaction]
        C[Update todos.assignee_id]
        D[Insert outbox_events row<br/>event=todo.assigned<br/>status=PENDING]
    end

    B --> C --> D --> E[Commit transaction]
    E --> F[(core-todo MySQL<br/>business tables + outbox_events)]

    subgraph R1[core-todo Broker Publisher]
        G[After-commit publish<br/>read committed outbox event]
        H[Publish todo.assigned to RabbitMQ]
        I[Mark outbox event PUBLISHED]
    end

    F --> G --> H --> I

    subgraph R2[Repair Publisher]
        J[Poll only old PENDING / FAILED events]
        K[Republish missing events]
        L[Mark PUBLISHED / DEAD]
    end

    F -. recovery path .-> J --> K --> L

    subgraph B1[Message Broker]
        M[RabbitMQ exchange<br/>todo.events]
        N[Queue<br/>todo.notification.queue]
        O[Queue<br/>todo.audit.queue]
        P[DLQ / retry queues]
    end

    H --> M
    K --> M
    M -->|todo.assigned| N
    M -->|todo.assigned| O
    N --> P

    subgraph C1[core-user Notification Consumers]
        Q[Consumer replica 1]
        R[Consumer replica 2]
        S[Consumer replica N]
    end

    N --> Q
    N --> R
    N --> S

    subgraph T2[core-user DB transaction]
        T[Insert notifications]
        U[Insert processed_events<br/>idempotency]
        V[Insert outbox_events row<br/>event=notification.email.requested]
    end

    Q --> T
    R --> T
    S --> T
    T --> U --> V --> W[Commit transaction]

    W --> X[(core-user MySQL<br/>notifications + processed_events + outbox_events)]
    X --> Y[After-commit email publish<br/>repair publisher as fallback]
    Y --> Z[RabbitMQ exchange<br/>user.events]
    Z --> AA[Queue<br/>email.queue]
    AA --> AB[EmailConsumer replicas]
    AB --> AC[SMTP / side effect]
    O --> AD[AuditConsumer replicas]

    subgraph A1[Autoscaling Signal]
        AE[queue depth / consumer lag<br/>oldest message age / unacked count]
        AF[KEDA / HPA scales consumer replicas]
    end

    N --> AE
    AA --> AE
    AE --> AF
    AF -. scale .-> Q
    AF -. scale .-> R
    AF -. scale .-> S
    AF -. scale .-> AB
```
