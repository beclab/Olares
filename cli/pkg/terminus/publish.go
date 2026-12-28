package terminus

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func firstRelease(cfg *action.Configuration, name string) (bool, error) {
	_, err := cfg.Releases.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return true, nil
	}
	return false, err
}

// A lost response is resolved through Helm history. Never replay an install
// over a pending revision, a different package or an unowned deployment.
func publishOnce(ctx context.Context, cfg *action.Configuration, settings *cli.EnvSettings, name, path, ns string, values map[string]any) error {
	ch, err := loader.Load(path)
	if err != nil {
		return err
	}
	data, err := json.Marshal([]any{ch.Raw, values})
	if err != nil {
		return err
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(data))
	input := make(map[string]any, len(values)+1)
	for k, v := range values {
		input[k] = v
	}
	input["trafficRelease"] = pin
	return publishRevision(cfg, name, ns, pin, func() error { return utils.InstallCharts(ctx, cfg, settings, name, path, "", ns, input) })
}

func publishRevision(cfg *action.Configuration, name, ns, pin string, publish func() error) error {
	var writeErr error
	last, err := cfg.Releases.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		writeErr = publish()
		last, err = cfg.Releases.Last(name)
	}
	if err != nil || last == nil || last.Info == nil {
		return publicationFailure("cannot confirm "+name+" release", errors.Join(writeErr, err), "")
	}
	if last.Name == name && last.Namespace == ns && last.Version == 1 && last.Info.Status == release.StatusDeployed &&
		pin != "" && last.Config["trafficRelease"] == pin {
		return nil
	}
	status := release.StatusUnknown
	switch last.Info.Status {
	case release.StatusFailed, release.StatusDeployed, release.StatusUninstalled, release.StatusUninstalling,
		release.StatusSuperseded, release.StatusPendingInstall, release.StatusPendingUpgrade, release.StatusPendingRollback:
		status = last.Info.Status
	}
	summary := fmt.Sprintf("unexpected %s revision=%d status=%s", name, last.Version, status)
	return publicationFailure(summary, writeErr, last.Info.Description)
}

// Keep the original error for errors.Is/As, but never log rendered values,
// admission expressions or an untrusted Helm description.
type publicationError struct {
	message string
	cause   error
}

func (e *publicationError) Error() string { return e.message }
func (e *publicationError) Unwrap() error { return e.cause }

var policyField = regexp.MustCompile(`ValidatingAdmissionPolicy(?:\.admissionregistration\.k8s\.io)? "([a-z0-9.-]{1,63})" is invalid: (spec\.(?:validations|variables|matchConditions)\[[0-9]{1,4}\]\.expression)`)
var celLocation = regexp.MustCompile(`compilation failed: ERROR: <input>:[0-9]{1,6}:[0-9]{1,6}(?:: undefined field '[a-zA-Z_][a-zA-Z_0-9]{0,31}')?`)

func publicationFailure(summary string, cause error, history string) error {
	// A retry or lost response may leave the diagnostic only in Helm history.
	detail := history
	location := celLocation.FindString(detail)
	if location == "" && cause != nil {
		detail = cause.Error()
		location = celLocation.FindString(detail)
	}
	var status apierrors.APIStatus
	switch {
	case location != "":
		if field := policyField.FindStringSubmatch(detail); field != nil {
			summary += ": ValidatingAdmissionPolicy " + field[1] + " " + field[2]
		}
		summary += ": CEL " + location
	case errors.Is(cause, context.DeadlineExceeded):
		summary += ": deadline exceeded"
	case errors.Is(cause, context.Canceled):
		summary += ": canceled"
	case errors.As(cause, &status):
		code := status.Status().Code
		summary += fmt.Sprintf(": Kubernetes API %d %s", code, http.StatusText(int(code)))
	}
	return &publicationError{summary + ". Inspect Helm history before resuming", cause}
}
