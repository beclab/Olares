package utils

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/go-resty/resty/v2"
	"k8s.io/klog/v2"
)

// What the machine's own display can do with one of its applications.
const (
	StartLauncherApp   = "start"
	StopLauncherApp    = "stop"
	RestartLauncherApp = "restart"
)

// ErrNoLauncherApp is an application the display does not list for this user.
var ErrNoLauncherApp = errors.New("no such application on this display")

// AppRefusedError is app-service's answer to an operation it did not begin.
type AppRefusedError struct {
	// Reason is app-service's name for a choice that somebody has to make
	// first, such as "computeBindingRequired". Often empty.
	Reason  string
	Message string
}

func (e *AppRefusedError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	switch e.Reason {
	case "computeBindingRequired":
		return "choose a GPU for this application in Market first"
	case "computeBindingUnavailable":
		return "no GPU is free for this application"
	}
	return "app-service refused: " + e.Reason
}

// How long an application may take to stop before a restart is given up. It
// then ends up stopped, which the display shows.
const (
	restartTimeout = 5 * time.Minute
	restartPoll    = 2 * time.Second
)

// launcherAppPower holds what an operation needs, so that tests can do without
// a cluster.
type launcherAppPower struct {
	list func(ctx context.Context, owner string) ([]LauncherApp, error)
	http *http.Client
	base string
	poll time.Duration
}

// OperateLauncherApp starts, stops or restarts an application of owner through
// app-service, the way Market does. It returns once app-service has accepted;
// ListLauncherApps tells how far it is.
func OperateLauncherApp(ctx context.Context, owner, name, action string) error {
	return launcherAppPower{
		list: ListLauncherApps,
		http: GetClusterHttpClient(),
		base: "http://app-service.os-framework.svc.cluster.local:6755",
		poll: restartPoll,
	}.operate(ctx, owner, name, action)
}

func (p launcherAppPower) operate(ctx context.Context, owner, name, action string) error {
	// Any other application is not this display's business.
	if state, err := p.state(ctx, owner, name); err != nil {
		return err
	} else if state == "" {
		return ErrNoLauncherApp
	}
	switch action {
	case StartLauncherApp:
		return p.post(ctx, owner, name, "resume")
	case StopLauncherApp:
		return p.post(ctx, owner, name, "suspend")
	case RestartLauncherApp:
		if err := p.post(ctx, owner, name, "suspend"); err != nil {
			return err
		}
		// Outlives the request, and must not hold on to its context: the server
		// uses that again for the next request.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), restartTimeout)
			defer cancel()
			if err := p.resumeOnceStopped(ctx, owner, name); err != nil {
				klog.Errorf("restart %s of %s: %v", name, owner, err)
			}
		}()
		return nil
	}
	return fmt.Errorf("unknown action %q", action)
}

func (p launcherAppPower) state(ctx context.Context, owner, name string) (string, error) {
	apps, err := p.list(ctx, owner)
	if err != nil {
		return "", err
	}
	for _, app := range apps {
		if app.Name == name {
			return app.State, nil
		}
	}
	return "", nil
}

func (p launcherAppPower) resumeOnceStopped(ctx context.Context, owner, name string) error {
	ticker := time.NewTicker(p.poll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("did not stop: %w", ctx.Err())
		case <-ticker.C:
		}
		// One failed read is no reason to leave it stopped.
		state, err := p.state(ctx, owner, name)
		if err != nil {
			klog.Warning("read the state of an application, ", err)
			continue
		}
		switch appv1alpha1.ApplicationManagerState(state) {
		case appv1alpha1.Stopped:
			return p.post(ctx, owner, name, "resume")
		case appv1alpha1.StopFailed, "":
			return fmt.Errorf("did not stop: %q", state)
		}
	}
}

func (p launcherAppPower) post(ctx context.Context, owner, name, operation string) error {
	resp, err := resty.NewWithClient(p.http).SetTimeout(30*time.Second).R().SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader(constants.BflUserKey, owner).
		SetBody("{}").
		Post(p.base + "/app-service/v1/apps/" + url.PathEscape(name) + "/" + operation)
	if err != nil {
		return err
	}
	// A refusal can come with status 200 and a code of its own.
	var answer struct {
		Code    int
		Message string
		Reason  string
		Data    struct{ Type string }
	}
	if err := json.Unmarshal(resp.Body(), &answer); err != nil {
		return fmt.Errorf("app-service answered %d without an envelope: %w", resp.StatusCode(), err)
	}
	if resp.StatusCode() == http.StatusOK && answer.Code == http.StatusOK {
		return nil
	}
	if answer.Reason == "" {
		answer.Reason = answer.Data.Type
	}
	return &AppRefusedError{Reason: answer.Reason, Message: answer.Message}
}
