package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

func init() { Routes = append(Routes, "POST /api/v1/assistant/conversations/{id}/new-segment") }

// SegmentOperationID identifies one explicit rotation and its retries.
type SegmentOperationID string

// NewSegmentRequest starts one idempotent rotation on the conversation's current execution.
type NewSegmentRequest struct {
	MachineID     wireids.MachineID  `json:"machine_id"`
	OperationID   SegmentOperationID `json:"operation_id"`
	ExpectedEpoch int64              `json:"expected_epoch"`
	Carry         string             `json:"carry"`
}
