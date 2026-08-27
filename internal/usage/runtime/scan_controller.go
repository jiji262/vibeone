package runtime

import (
	"context"
	"errors"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	usageService "cursor/internal/usage/service"
)

// ScanScheduler is deliberately the Scheduler's queue-backed entrypoint.
type ScanScheduler interface {
	SubmitManual(usage.ScanRequest) (agent.ScanSubmission, error)
	Status(string) (agent.ScanSubmission, error)
	StopActive() bool
}

// ScanController adapts the agent scheduler to service.ScanController.
type ScanController struct{ scheduler ScanScheduler }

func NewScanController(scheduler ScanScheduler) (*ScanController, error) {
	if scheduler == nil {
		return nil, errors.New("usage scan controller requires a scheduler")
	}
	return &ScanController{scheduler: scheduler}, nil
}

func (controller *ScanController) Submit(ctx context.Context, request usage.ScanRequest) (usageService.ScanSubmission, error) {
	if ctx == nil {
		return usageService.ScanSubmission{}, errors.New("usage scan context is required")
	}
	if err := ctx.Err(); err != nil {
		return usageService.ScanSubmission{}, err
	}
	if err := usage.ValidateScanRequest(request); err != nil {
		return usageService.ScanSubmission{}, err
	}
	submission, err := controller.scheduler.SubmitManual(cloneScanRequest(request))
	return scanSubmission(submission), err
}

func (controller *ScanController) Status(ctx context.Context, queueToken string) (usageService.ScanSubmission, error) {
	if ctx == nil {
		return usageService.ScanSubmission{}, errors.New("usage scan context is required")
	}
	if err := ctx.Err(); err != nil {
		return usageService.ScanSubmission{}, err
	}
	if queueToken == "" {
		return usageService.ScanSubmission{}, errors.New("usage scan queue token is required")
	}
	submission, err := controller.scheduler.Status(queueToken)
	return scanSubmission(submission), err
}

func scanSubmission(submission agent.ScanSubmission) usageService.ScanSubmission {
	return usageService.ScanSubmission{
		State: string(submission.State), QueueToken: submission.QueueToken,
		RunToken: submission.RunToken, Failed: submission.Failed,
		Request: cloneScanRequest(submission.Job.Request),
	}
}

func cloneScanRequest(request usage.ScanRequest) usage.ScanRequest {
	request.SourceIDs = append([]string(nil), request.SourceIDs...)
	return request
}

func (controller *ScanController) Stop(ctx context.Context) (bool, error) {
	if ctx == nil {
		return false, errors.New("usage scan context is required")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return controller.scheduler.StopActive(), nil
}

var _ usageService.ScanController = (*ScanController)(nil)
