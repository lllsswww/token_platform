package collector

import (
	"fmt"
	"hash/fnv"
	"net"
)

// AcquireLock stops a second collector (or the inventory simulator) for the
// same cluster_ref on this machine. Both bind 127.0.0.1 on the same port
// derived from the cluster name, in the range invsim uses. The operating
// system releases the port when the process exits. Two machines are not
// visible to each other; run one replica per cluster.
func AcquireLock(cluster string) (release func(), err error) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(cluster))
	addr := fmt.Sprintf("127.0.0.1:%d", 41000+h.Sum32()%2000)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("another collector for cluster %q seems to be running (cannot bind %s): %w", cluster, addr, err)
	}
	return func() { _ = l.Close() }, nil
}
