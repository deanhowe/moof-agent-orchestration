package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"moof-agent-orchestration/internal/queue"
	"moof-agent-orchestration/internal/runner"
)

// Request is the optional structured protocol for a local harness bridge.
// Never pass a lease token, the lead checkout, or the credential values here.
type Request struct {
	ID     int      `json:"id"`
	Mode   string   `json:"mode"`
	Paths  []string `json:"paths,omitempty"`
	Prompt string   `json:"prompt"`
}

type Reply struct {
	ID     int    `json:"id"`
	Result string `json:"result"`
}

func invoke(ctx context.Context, j queue.Job, lane Lane, dir string) (runner.Result, error) {
	input := j.Prompt + "\n"
	if lane.Adapter == "json" {
		b, err := json.Marshal(Request{j.ID, lane.Mode, lane.Paths, j.Prompt})
		if err != nil {
			return runner.Result{}, err
		}
		input = string(b) + "\n"
	}
	result, err := runner.Run(ctx, runner.Spec{Command: lane.Command, Dir: dir, Env: lane.Env, Input: input})
	if err != nil {
		return result, err
	}
	if result.Truncated {
		return result, errors.New("adapter response exceeded 32 KiB")
	}
	if lane.Adapter == "json" {
		var reply Reply
		if err := Decode([]byte(result.Output), &reply); err != nil || reply.ID != j.ID {
			return result, errors.New("invalid JSON reply or mismatched job id")
		}
		result.Output = reply.Result
	}
	if strings.TrimSpace(result.Output) == "" {
		return result, errors.New("empty adapter response")
	}
	return result, nil
}

func verify(ctx context.Context, l Lane, dir string) error {
	if len(l.Check) == 0 {
		return nil
	}
	// The check is a separate process. It gets no lane credentials.
	_, err := runner.Run(ctx, runner.Spec{Command: l.Check, Dir: dir})
	if err != nil {
		return fmt.Errorf("acceptance check failed: %w", err)
	}
	return nil
}
