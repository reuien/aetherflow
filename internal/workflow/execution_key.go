package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// StableNodeExecutionKey identifies a logical side effect across retries and recovery.
func StableNodeExecutionKey(runID, nodeID string, generation int64) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("aetherflow/node/%s/%s/%d", runID, nodeID, generation)))
	return "af_" + hex.EncodeToString(digest[:])
}
