package routing

import "context"

// reserveSlot is filled by least_conn when it increments inflight during Select.
// The route middleware reads it and releases the slot after the request.
type reserveSlot struct {
	channelID int64
}

type reserveCtxKey struct{}

func WithReserve(ctx context.Context) (context.Context, *reserveSlot) {
	slot := &reserveSlot{}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, reserveCtxKey{}, slot), slot
}

func (s *reserveSlot) ChannelID() int64 {
	if s == nil {
		return 0
	}
	return s.channelID
}

// NoteReserved records a channel whose in-flight slot the route middleware must Leave.
func NoteReserved(ctx context.Context, channelID int64) {
	markReserved(ctx, channelID)
}

func markReserved(ctx context.Context, channelID int64) {
	if ctx == nil || channelID <= 0 {
		return
	}
	slot, _ := ctx.Value(reserveCtxKey{}).(*reserveSlot)
	if slot == nil {
		return
	}
	slot.channelID = channelID
}
