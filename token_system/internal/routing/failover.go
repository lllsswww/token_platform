package routing

import "token_system/internal/snapshot"

// Switchable is an upstream result that may try another channel
// before any status line is written to the client.
// Status 0 is a dial failure. 401 is not in this list: key rotation handles it inside one channel.
func Switchable(status int) bool {
	switch status {
	case 0, 408, 429, 502, 503, 504, 529:
		return true
	default:
		return false
	}
}

// HighestPriority keeps the candidates with the largest priority.
// A missing priority is 0. Higher numbers are tried first.
func HighestPriority(list []snapshot.RouteTarget) []snapshot.RouteTarget {
	if len(list) == 0 {
		return nil
	}
	max := list[0].Priority
	for _, t := range list[1:] {
		if t.Priority > max {
			max = t.Priority
		}
	}
	out := make([]snapshot.RouteTarget, 0, len(list))
	for _, t := range list {
		if t.Priority == max {
			out = append(out, t)
		}
	}
	return out
}

// DropChannel removes one channel from this request's remaining candidates.
func DropChannel(list []snapshot.RouteTarget, channelID int64) []snapshot.RouteTarget {
	out := make([]snapshot.RouteTarget, 0, len(list))
	for _, t := range list {
		if t.ChannelID != channelID {
			out = append(out, t)
		}
	}
	return out
}
