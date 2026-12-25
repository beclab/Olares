package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// codeAppHasDependents is Market's refusal of an uninstall or upgrade that
// would break or degrade other installed apps. Repeating the request with
// ignoreDependents confirms it.
const codeAppHasDependents = "app_has_dependents"

// appDependent is one entry of that refusal's data.dependents.
type appDependent struct {
	Name         string `json:"name"`
	Title        string `json:"title"`
	Owner        string `json:"owner"`
	Mandatory    bool   `json:"mandatory"`
	VersionRange string `json:"versionRange"`
	State        string `json:"state"`
}

// dependentsError is that refusal with the apps spelled out and the flag that
// goes past it.
type dependentsError struct {
	cause      *APIError
	dependents []appDependent
}

func (e *dependentsError) Unwrap() error { return e.cause }

func (e *dependentsError) Error() string {
	var b strings.Builder
	b.WriteString(e.cause.Error())
	for _, d := range e.dependents {
		kind := "required"
		if !d.Mandatory {
			kind = "optional"
		}
		fmt.Fprintf(&b, "\n  %s (user %s, %s): %s dependency", d.Name, d.Owner, valueOrUnknown(d.State), kind)
		if d.VersionRange != "" {
			fmt.Fprintf(&b, ", version %s", d.VersionRange)
		}
	}
	b.WriteString("\nre-run with --ignore-dependents to go ahead anyway")
	return b.String()
}

// explainDependents turns an app_has_dependents refusal into a
// dependentsError and returns every other error unchanged.
func explainDependents(err error) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != codeAppHasDependents {
		return err
	}
	var data struct {
		Dependents []appDependent `json:"dependents"`
	}
	// Without a readable list the backend's message, which names the apps,
	// still says enough.
	_ = json.Unmarshal(apiErr.Data, &data)
	return &dependentsError{cause: apiErr, dependents: data.Dependents}
}
