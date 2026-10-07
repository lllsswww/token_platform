package admission

// AlgoOp is one Redis (or test-memory) admission against a single rule.
// Threshold 0 records a signed adjustment and does not deny. That path is TPM reconcile.
type AlgoOp struct {
	Algo      string
	Key       string
	Delta     int64
	Threshold int64
	WindowMS  int64
	TTLSec    int64
	Rollback  bool
	NowMS     int64
	Member    string
}

type AlgoResult struct {
	Allowed    bool
	Current    int64
	RetryAfter int
}
