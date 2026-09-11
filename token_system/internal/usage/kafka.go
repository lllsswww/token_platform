package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"
)

// KafkaEmitter produces usage events. Partition key is tenant_id.
type KafkaEmitter struct {
	w *kafka.Writer
}

func NewKafkaEmitter(brokers []string, topic string) (*KafkaEmitter, error) {
	brokers = SplitBrokers(brokers)
	if len(brokers) == 0 {
		return nil, errors.New("kafka brokers required")
	}
	if strings.TrimSpace(topic) == "" {
		topic = TopicUsageEvent
	}
	return &KafkaEmitter{
		w: &kafka.Writer{
			Addr:                   kafka.TCP(brokers...),
			Topic:                  topic,
			Balancer:               &kafka.Hash{},
			RequiredAcks:           kafka.RequireOne,
			BatchTimeout:           40 * time.Millisecond,
			BatchSize:              100,
			AllowAutoTopicCreation: true,
			MaxAttempts:            3,
		},
	}, nil
}

func (e *KafkaEmitter) Emit(ctx context.Context, ev Event) error {
	if e == nil || e.w == nil {
		return errors.New("kafka emitter not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev.Normalize()
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	key := strconv.FormatInt(ev.TenantID, 10)
	return e.w.WriteMessages(ctx, kafka.Message{
		Key:   []byte(key),
		Value: body,
		Time:  ev.CreatedAt,
	})
}

func (e *KafkaEmitter) Close() error {
	if e == nil || e.w == nil {
		return nil
	}
	return e.w.Close()
}

func SplitBrokers(in []string) []string {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" || strings.EqualFold(part, "off") {
				continue
			}
			out = append(out, part)
		}
	}
	return out
}

func ParseBrokers(raw string) []string {
	return SplitBrokers([]string{raw})
}

type PipelineLag struct {
	Topic     string `json:"topic"`
	Group     string `json:"group"`
	Lag       int64  `json:"lag"`
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
}

func FetchGroupLag(ctx context.Context, brokers []string, topic, group string) PipelineLag {
	out := PipelineLag{Topic: topic, Group: group}
	brokers = SplitBrokers(brokers)
	if len(brokers) == 0 {
		out.Error = "kafka brokers empty"
		return out
	}
	if ctx == nil {
		ctx = context.Background()
	}
	client := &kafka.Client{Addr: kafka.TCP(brokers...), Timeout: 3 * time.Second}
	parts, err := listPartitionIDs(ctx, client, topic)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if len(parts) == 0 {
		out.Available = true
		return out
	}
	offsetReq := make(map[string][]kafka.OffsetRequest, 1)
	offsetReq[topic] = make([]kafka.OffsetRequest, 0, len(parts))
	for _, p := range parts {
		offsetReq[topic] = append(offsetReq[topic], kafka.OffsetRequest{Partition: p, Timestamp: kafka.LastOffset})
	}
	listed, err := client.ListOffsets(ctx, &kafka.ListOffsetsRequest{Topics: offsetReq})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	hwm := map[int]int64{}
	if topicOff, ok := listed.Topics[topic]; ok {
		for _, p := range topicOff {
			hwm[p.Partition] = p.LastOffset
		}
	}
	fetched, err := client.OffsetFetch(ctx, &kafka.OffsetFetchRequest{
		GroupID: group,
		Topics:  map[string][]int{topic: parts},
	})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	committed := map[int]int64{}
	if gt, ok := fetched.Topics[topic]; ok {
		for _, p := range gt {
			if p.CommittedOffset >= 0 {
				committed[p.Partition] = p.CommittedOffset
			}
		}
	}
	var lag int64
	for _, p := range parts {
		last := hwm[p]
		if last < 0 {
			continue
		}
		cur, ok := committed[p]
		if !ok || cur < 0 {
			lag += last
			continue
		}
		if last > cur {
			lag += last - cur
		}
	}
	out.Lag = lag
	out.Available = true
	return out
}

func EnsureTopics(ctx context.Context, brokers []string, topics ...string) error {
	brokers = SplitBrokers(brokers)
	if len(brokers) == 0 {
		return errors.New("kafka brokers empty")
	}
	conn, err := kafka.DialContext(ctx, "tcp", brokers[0])
	if err != nil {
		return err
	}
	defer conn.Close()
	controller, err := conn.Controller()
	if err != nil {
		return err
	}
	ctrl, err := kafka.DialContext(ctx, "tcp", fmt.Sprintf("%s:%d", controller.Host, controller.Port))
	if err != nil {
		return err
	}
	defer ctrl.Close()
	cfgs := make([]kafka.TopicConfig, 0, len(topics))
	for _, t := range topics {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		cfgs = append(cfgs, kafka.TopicConfig{
			Topic:             t,
			NumPartitions:     3,
			ReplicationFactor: 1,
		})
	}
	if len(cfgs) == 0 {
		return nil
	}
	err = ctrl.CreateTopics(cfgs...)
	if err == nil {
		return nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "already exists") {
		return nil
	}
	return err
}

func listPartitionIDs(ctx context.Context, client *kafka.Client, topic string) ([]int, error) {
	meta, err := client.Metadata(ctx, &kafka.MetadataRequest{Topics: []string{topic}})
	if err != nil {
		return nil, err
	}
	ids := make([]int, 0)
	for _, t := range meta.Topics {
		if t.Name != topic {
			continue
		}
		if t.Error != nil {
			return nil, fmt.Errorf("topic %s: %v", topic, t.Error)
		}
		for _, p := range t.Partitions {
			ids = append(ids, p.ID)
		}
	}
	return ids, nil
}
