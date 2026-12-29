//go:build windows

package svcwrap

import (
	"context"
	"time"

	"github.com/jonlabelle/nssm-redux/internal/runtime"
	"golang.org/x/sys/windows/svc"
)

func (h *serviceHandler) prepareHookOutput(requests <-chan svc.ChangeRequest, changes chan<- svc.Status, status *svc.Status, hooks *hookRunner) (string, error) {
	cfg := hooks.cfg
	if !hooks.redirectsOutput() {
		return "", nil
	}
	hooks.closeOutput()
	if status.State == svc.StartPending {
		// Opening the two streams may rotate each one before the startup hook runs.
		wait := hookTimeout + 5*time.Second
		if cfg.Logging.Enabled {
			wait += 2 * cfg.Logging.RotateDelay
		}
		status.CheckPoint++
		status.WaitHint = waitHintFor(wait)
		changes <- *status
	}

	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	type preparedOutput struct {
		output *runtime.Output
		err    error
	}
	ready := make(chan preparedOutput, 1)
	go func() {
		output, err := runtime.OpenOutput(ctx, cfg)
		ready <- preparedOutput{output, err}
	}()

	var stop string
	var queued []svc.ChangeRequest
	rotationQueued := false
	serviceDone := h.ctx.Done()
	for {
		select {
		case <-serviceDone:
			if stop == "" {
				stop = "STOP"
			}
			cancel()
			serviceDone = nil
		case request, ok := <-requests:
			if !ok {
				requests = nil
				if stop == "" {
					stop = "STOP"
				}
				cancel()
				continue
			}
			switch request.Cmd {
			case svc.Stop, svc.Shutdown:
				if stop == "" {
					stop = controlName(request.Cmd)
				}
				cancel()
			case svc.Interrogate:
				changes <- *status
			case rotateControl:
				if stop == "" && !rotationQueued {
					queued = append(queued, request)
					rotationQueued = true
				}
			case svc.PowerEvent:
				if stop != "" {
					continue
				}
				if status.State == svc.StartPending {
					queued = append(queued, request)
				} else {
					hooks.queuePowerEvent(request.EventType)
				}
			}
		case result := <-ready:
			if stop == "" && h.ctx.Err() != nil {
				stop = "STOP"
			}
			if stop != "" {
				hooks.output = result.output
				return stop, nil
			}
			if result.err != nil {
				return "", result.err
			}
			hooks.output = result.output
			for _, request := range queued {
				hooks.handleRuntimeControl(request, nil)
			}
			return "", nil
		}
	}
}
