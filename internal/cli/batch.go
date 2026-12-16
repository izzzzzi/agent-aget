package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/izzzzzi/agent-aget/internal/page"
	"github.com/spf13/cobra"
)

var errUnsupportedGetKind = errors.New("unsupported get kind")

type batchStep struct {
	NoLinks   bool    `json:"no_links,omitempty"`
	Cmd       string  `json:"cmd"`
	Selector  string  `json:"selector,omitempty"`
	Ref       string  `json:"ref,omitempty"`
	Text      *string `json:"text,omitempty"`
	Key       string  `json:"key,omitempty"`
	Direction string  `json:"direction,omitempty"`
	Pixels    int     `json:"pixels,omitempty"`
	Kind      string  `json:"kind,omitempty"`
	URL       string  `json:"url,omitempty"`
	Load      string  `json:"load,omitempty"`
	Appear    string  `json:"appear,omitempty"`
	Force     bool    `json:"force,omitempty"`
	Value     string  `json:"value,omitempty"`
	Confirm   bool    `json:"confirm,omitempty"`
	Limit     int     `json:"limit,omitempty"`
	Clean     bool    `json:"clean,omitempty"`
}

type batchError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type batchResponse struct {
	OK          bool             `json:"ok"`
	SID         string           `json:"sid"`
	Results     []map[string]any `json:"results"`
	FailedIndex *int             `json:"failed_index,omitempty"`
	Error       *batchError      `json:"error,omitempty"`
}

func newBatchCommand() *cobra.Command {
	var sid string
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   "batch",
		Short: "Run page commands from a JSON stdin batch",
		Args:  noPositionalArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !fromStdin {
				return writeInvalidArgs(cmd, "stdin flag required")
			}
			record, err := lookupSession(cmd, sid)
			if err != nil {
				return err
			}
			steps, err := readBatchSteps(cmd.InOrStdin())
			if err != nil {
				return writeBatchFailure(cmd, batchResponse{
					OK:      false,
					SID:     sid,
					Results: []map[string]any{},
					Error:   &batchError{Code: "invalid_json", Message: err.Error()},
				})
			}

			ctx, cancel := pageOperationContext()
			defer cancel()
			svc, err := pageServiceForRecord(ctx, record, true)
			if err != nil {
				return writeBatchFailure(cmd, batchResponse{
					OK:      false,
					SID:     sid,
					Results: []map[string]any{},
					Error:   &batchError{Code: "page_connect_failed", Message: err.Error()},
				})
			}
			svc = applyConfirmFlag(cmd, svc)
			defer svc.Close(context.Background())

			results := make([]map[string]any, 0, len(steps))
			for index, step := range steps {
				result, stepErr := runBatchStep(ctx, svc, sid, step)
				if stepErr != nil {
					code := batchErrorCode(step, stepErr)
					return writeBatchFailure(cmd, batchResponse{
						OK:          false,
						SID:         sid,
						Results:     results,
						FailedIndex: &index,
						Error:       &batchError{Code: code, Message: stepErr.Error()},
					})
				}
				if commands, ok := result["next_commands"].([]string); ok {
					result["next_commands"] = contextCommands(commands, record)
				}
				results = append(results, result)
			}
			return writeJSON(cmd, batchResponse{OK: true, SID: sid, Results: results})
		},
	}
	cmd.Flags().StringVarP(&sid, "sid", "s", "", "session id")
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "read JSON batch from stdin")
	addConfirmFlag(cmd)
	configureAgentHelp(cmd)
	addContextFlags(cmd)
	return cmd
}

func readBatchSteps(r io.Reader) ([]batchStep, error) {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	var steps []batchStep
	if err := decoder.Decode(&steps); err != nil {
		return nil, err
	}
	if steps == nil {
		steps = []batchStep{}
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("stdin must contain one JSON array")
	}
	return steps, nil
}

func runBatchStep(ctx context.Context, svc *page.Service, sid string, step batchStep) (map[string]any, error) {
	if step.NoLinks && step.Cmd != "snapshot" {
		return nil, errors.New("no_links requires snapshot")
	}
	stepSvc := svc
	if step.Confirm {
		// Copy so per-step confirmation never leaks into the next step.
		stepSvc = svc.WithConfirmedCopy(true)
	}
	switch step.Cmd {
	case "snapshot":
		result, err := stepSvc.Snapshot(ctx, page.SnapshotOptions{SID: sid, NoLinks: step.NoLinks})
		if err != nil {
			return nil, err
		}
		out := map[string]any{
			"cmd":           "snapshot",
			"ok":            true,
			"sid":           result.SID,
			"url":           result.URL,
			"title":         result.Title,
			"elements":      result.Elements,
			"next_commands": result.NextCommands,
		}
		if result.OmittedLinks > 0 {
			out["omitted_links"] = result.OmittedLinks
		}
		return out, nil
	case "click":
		if err := validateBatchTarget(step); err != nil {
			return nil, err
		}
		if step.Force {
			if err := stepSvc.ClickForceTarget(ctx, batchTarget(sid, step)); err != nil {
				return nil, err
			}
		} else {
			if err := stepSvc.ClickTarget(ctx, batchTarget(sid, step)); err != nil {
				return nil, err
			}
		}
		result := batchTargetResult("click", step)
		if step.Force {
			result["force"] = true
		}
		return result, nil
	case "fill":
		if err := validateBatchTarget(step); err != nil {
			return nil, err
		}
		if step.Text == nil {
			return nil, errors.New("text required")
		}
		if err := stepSvc.Fill(ctx, page.FillOptions{Target: batchTarget(sid, step), Text: *step.Text}); err != nil {
			return nil, err
		}
		result := batchTargetResult("fill", step)
		result["text_len"] = len(*step.Text)
		return result, nil
	case "type":
		if err := validateBatchTarget(step); err != nil {
			return nil, err
		}
		if step.Text == nil {
			return nil, errors.New("text required")
		}
		if err := stepSvc.TypeTarget(ctx, batchTarget(sid, step), *step.Text); err != nil {
			return nil, err
		}
		result := batchTargetResult("type", step)
		result["text_len"] = len(*step.Text)
		return result, nil
	case "select":
		if err := validateBatchTarget(step); err != nil {
			return nil, err
		}
		if step.Value == "" {
			return nil, errors.New("value required")
		}
		if err := stepSvc.Select(ctx, batchTarget(sid, step), step.Value); err != nil {
			return nil, err
		}
		result := batchTargetResult("select", step)
		result["value"] = step.Value
		return result, nil
	case "check":
		if err := validateBatchTarget(step); err != nil {
			return nil, err
		}
		if err := stepSvc.Check(ctx, batchTarget(sid, step)); err != nil {
			return nil, err
		}
		return batchTargetResult("check", step), nil
	case "uncheck":
		if err := validateBatchTarget(step); err != nil {
			return nil, err
		}
		if err := stepSvc.Uncheck(ctx, batchTarget(sid, step)); err != nil {
			return nil, err
		}
		return batchTargetResult("uncheck", step), nil
	case "navigate":
		if step.URL == "" {
			return nil, errors.New("url required")
		}
		if !strings.HasPrefix(step.URL, "http://") && !strings.HasPrefix(step.URL, "https://") {
			return nil, errors.New("url must be http:// or https://")
		}
		if err := stepSvc.Navigate(ctx, step.URL, true); err != nil {
			return nil, err
		}
		return map[string]any{"cmd": "navigate", "ok": true, "url": step.URL}, nil
	case "read":
		res, err := stepSvc.Read(ctx, page.ReadOptions{Limit: step.Limit, Clean: step.Clean})
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"cmd":           "read",
			"ok":            true,
			"url":           res.URL,
			"title":         res.Title,
			"text":          res.Text,
			"truncated":     res.Truncated,
			"clean_enabled": res.CleanEnabled,
			"clean_dropped": res.CleanDropped,
		}, nil
	case "press":
		if step.Key == "" {
			return nil, errors.New("key required")
		}
		if err := stepSvc.Press(ctx, page.PressOptions{Key: step.Key}); err != nil {
			return nil, err
		}
		return map[string]any{"cmd": "press", "ok": true, "key": step.Key}, nil
	case "wait":
		if countBatchWaitConditions(step) != 1 {
			return nil, errors.New("exactly one wait condition required")
		}
		if step.Ref != "" {
			return nil, errors.New("ref is not supported for wait")
		}
		if step.Appear != "" {
			if err := stepSvc.WaitAppearTarget(ctx, page.ActionTarget{Selector: step.Appear}); err != nil {
				return nil, err
			}
			return map[string]any{"cmd": "wait", "ok": true, "appear": step.Appear}, nil
		}
		text := ""
		if step.Text != nil {
			text = *step.Text
		}
		if err := stepSvc.Wait(ctx, page.WaitOptions{Target: page.ActionTarget{Selector: step.Selector}, Text: text, URL: step.URL, Load: step.Load}); err != nil {
			return nil, err
		}
		return map[string]any{"cmd": "wait", "ok": true}, nil
	case "scroll":
		if step.Direction == "" {
			return nil, errors.New("direction required")
		}
		pixels := step.Pixels
		if pixels == 0 {
			pixels = 800
		}
		if err := stepSvc.Scroll(ctx, page.ScrollOptions{Direction: step.Direction, Pixels: pixels}); err != nil {
			return nil, err
		}
		return map[string]any{"cmd": "scroll", "ok": true, "direction": step.Direction, "pixels": pixels}, nil
	case "get":
		if !validGetKind(step.Kind) {
			return nil, fmt.Errorf("%w %s", errUnsupportedGetKind, step.Kind)
		}
		needsTarget := step.Kind == "text" || step.Kind == "html" || step.Kind == "value"
		if needsTarget {
			if err := validateBatchTarget(step); err != nil {
				return nil, err
			}
		} else if step.Selector != "" || step.Ref != "" {
			return nil, errors.New("selector/ref only valid for text, html, or value")
		}
		value, err := stepSvc.Get(ctx, page.GetOptions{Kind: step.Kind, Target: batchTarget(sid, step)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"cmd": "get", "ok": true, "kind": step.Kind, "value": value}, nil
	default:
		if step.Cmd == "" {
			return nil, errors.New("cmd required")
		}
		return nil, fmt.Errorf("unsupported command %s", step.Cmd)
	}
}

func validateBatchTarget(step batchStep) error {
	if step.Selector == "" && step.Ref == "" {
		return errors.New("selector or ref required")
	}
	if step.Selector != "" && step.Ref != "" {
		return errors.New("selector and ref are mutually exclusive")
	}
	return nil
}

func batchTarget(sid string, step batchStep) page.ActionTarget {
	return page.ActionTarget{SID: sid, Selector: step.Selector, Ref: step.Ref}
}

func batchTargetResult(command string, step batchStep) map[string]any {
	result := map[string]any{"cmd": command, "ok": true}
	if step.Selector != "" {
		result["selector"] = step.Selector
	}
	if step.Ref != "" {
		result["ref"] = step.Ref
	}
	return result
}

func batchErrorCode(step batchStep, err error) string {
	if code := actionErrorCode(err); code != "" {
		return code
	}
	if step.Cmd == "wait" {
		switch err.Error() {
		case "exactly one wait condition required", "ref is not supported for wait", "no_links requires snapshot":
			return "invalid_args"
		default:
			return "page_wait_timeout"
		}
	}
	if errors.Is(err, errUnsupportedGetKind) {
		return "invalid_args"
	}
	switch step.Cmd {
	case "", "click", "fill", "type", "select", "check", "uncheck", "navigate", "read", "press", "scroll", "get", "snapshot":
		if isBatchValidationError(err) {
			return "invalid_args"
		}
		return "page_action_failed"
	default:
		return "invalid_args"
	}
}

func countBatchWaitConditions(step batchStep) int {
	count := countNonEmpty(step.Selector, step.URL, step.Load, step.Appear)
	if step.Text != nil {
		count++
	}
	return count
}

func isBatchValidationError(err error) bool {
	switch err.Error() {
	case "no_links requires snapshot", "selector or ref required",
		"selector and ref are mutually exclusive",
		"text required",
		"key required",
		"direction required",
		"cmd required",
		"value required",
		"url required",
		"url must be http:// or https://",
		"selector/ref only valid for text, html, or value":
		return true
	default:
		return false
	}
}

func writeBatchFailure(cmd *cobra.Command, response batchResponse) error {
	if response.Results == nil {
		response.Results = []map[string]any{}
	}
	if err := writeJSON(cmd, response); err != nil {
		return err
	}
	if response.Error == nil {
		return errors.New("batch failed")
	}
	return errors.New(response.Error.Message)
}
