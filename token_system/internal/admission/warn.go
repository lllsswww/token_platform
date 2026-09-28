package admission

import "context"

// SafeNotify runs the quota callback. A panic here must not fail the allow decision.
func SafeNotify(fn func(QuotaWarn), w QuotaWarn) {
	if fn == nil {
		return
	}
	defer func() { _ = recover() }()
	fn(w)
}

// TrySendQuota enqueues a warning without waiting. A full or closed channel is dropped.
func TrySendQuota(ch chan<- QuotaWarn, w QuotaWarn) (sent bool) {
	if ch == nil {
		return false
	}
	defer func() {
		if recover() != nil {
			sent = false
		}
	}()
	select {
	case ch <- w:
		return true
	default:
		return false
	}
}

// DrainQuotaWarns reads the memory queue. The handler runs off the gateway allow path.
func DrainQuotaWarns(ctx context.Context, ch <-chan QuotaWarn, handle func(QuotaWarn)) {
	if ch == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case w, ok := <-ch:
			if !ok {
				return
			}
			if handle == nil {
				continue
			}
			func() {
				defer func() { _ = recover() }()
				handle(w)
			}()
		}
	}
}
