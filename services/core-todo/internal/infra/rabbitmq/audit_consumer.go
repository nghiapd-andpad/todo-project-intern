package rabbitmq

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"

	"github.com/nghiapd-andpad/todo-project-intern/services/core-todo/internal/config"
	"github.com/nghiapd-andpad/todo-project-intern/services/core-todo/internal/domain/gateway"
	gatewayinput "github.com/nghiapd-andpad/todo-project-intern/services/core-todo/internal/domain/gateway/input"
	logutil "github.com/nghiapd-andpad/todo-project-intern/services/core-todo/internal/utils/logger"
)

// AuditConsumer subscribes to the audit queue and writes an audit_log row for every domain event it receives.
type AuditConsumer struct {
	conn         *amqp.Connection
	auditLogCmds gateway.AuditLogCommandsGateway
	cfg          *config.Config
	logger       *zap.Logger
}

func NewAuditConsumer(
	conn *amqp.Connection,
	auditLogCmds gateway.AuditLogCommandsGateway,
	cfg *config.Config,
	zapLogger *zap.Logger,
) *AuditConsumer {
	if zapLogger == nil {
		zapLogger = zap.NewNop()
	}

	return &AuditConsumer{
		conn:         conn,
		auditLogCmds: auditLogCmds,
		cfg:          cfg,
		logger: zapLogger.With(
			zap.String("component", "audit_consumer"),
		),
	}
}

// Start opens a channel, sets QoS, and begins consuming in the background.
// It returns immediately; the goroutine runs until ctx is cancelled.
func (c *AuditConsumer) Start(ctx context.Context) error {
	ch, err := c.conn.Channel()
	if err != nil {
		return fmt.Errorf("audit consumer: open channel: %w", err)
	}

	if err := ch.Qos(c.cfg.RabbitMQAuditPrefetchCount, 0, false); err != nil {
		_ = ch.Close()
		return fmt.Errorf("audit consumer: set qos: %w", err)
	}

	deliveries, err := ch.Consume(
		c.cfg.RabbitMQAuditQueue,
		"audit-consumer",
		false,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("audit consumer: start consume: %w", err)
	}

	logutil.Info(ctx, "audit consumer started",
		zap.String("queue", c.cfg.RabbitMQAuditQueue),
		zap.Int("prefetch", c.cfg.RabbitMQAuditPrefetchCount),
	)

	go func() {
		defer func() {
			_ = ch.Close()
			logutil.Info(ctx, "audit consumer stopped")
		}()

		for {
			select {
			case <-ctx.Done():
				return
			case d, ok := <-deliveries:
				if !ok {
					logutil.Error(ctx, "audit consumer: delivery channel closed")
					return
				}
				c.handle(ctx, d)
			}
		}
	}()

	return nil
}

// auditPayload is the minimal shape we extract from any domain event payload to write an audit log row.
// All domain events carry at least actor_id and occurred_at so this struct is safe across event types.
type auditPayload struct {
	ActorID    int64     `json:"actor_id"`
	OccurredAt time.Time `json:"occurred_at"`
	TodoID     int64     `json:"todo_id"`
	TodoListID int64     `json:"todo_list_id"`
}

func resolveEntity(routingKey string, p auditPayload) (entityType string, entityID int64) {
	switch {
	case len(routingKey) >= 9 && routingKey[:9] == "todo_list":
		return "todo_list", p.TodoListID
	default:
		return "todo", p.TodoID
	}
}

func (c *AuditConsumer) handle(ctx context.Context, d amqp.Delivery) {
	logger := c.logger.With(
		zap.String("routing_key", d.RoutingKey),
		zap.Uint64("delivery_tag", d.DeliveryTag),
	)

	var p auditPayload
	if err := json.Unmarshal(d.Body, &p); err != nil {
		logger.Error("audit consumer: unmarshal payload failed — discarding",
			zap.Error(err),
			zap.ByteString("body", d.Body),
		)
		_ = d.Ack(false)
		return
	}

	entityType, entityID := resolveEntity(d.RoutingKey, p)

	if err := c.auditLogCmds.Create(ctx, &gatewayinput.CreateAuditLog{
		ActorID:    p.ActorID,
		EventName:  d.RoutingKey,
		EntityType: entityType,
		EntityID:   entityID,
		Payload:    d.Body,
	}); err != nil {
		logger.Error("audit consumer: insert audit log failed — requeuing",
			zap.Error(err),
		)
		_ = d.Nack(false, true)
		return
	}

	_ = d.Ack(false)

	logger.Debug("audit consumer: event logged",
		zap.String("event_name", d.RoutingKey),
		zap.Int64("actor_id", p.ActorID),
	)
}
