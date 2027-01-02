package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/oac"
	"sigs.k8s.io/yaml"
)

// defaultReasonLocale is the language of the main manifest.
const defaultReasonLocale = "en-US"

// credentialRequests returns permission.credentials together with the reasons
// translated in i18n/<locale>/OlaresManifest.yaml. Translations contribute
// nothing but reasons.
func credentialRequests(chartPath string, cfg *appcfg.AppConfiguration) ([]appcfg.CredentialRequest, error) {
	declared := cfg.Permission.Credentials
	if len(declared) == 0 {
		return nil, nil
	}
	if cfg.Permission.ServiceAccount == nil || *cfg.Permission.ServiceAccount == "" || *cfg.Permission.ServiceAccount == "default" {
		return nil, fmt.Errorf("permission.credentials requires a dedicated permission.serviceAccount")
	}
	requests := make([]appcfg.CredentialRequest, len(declared))
	byName := make(map[string]*appcfg.CredentialRequest, len(declared))
	for i, c := range declared {
		requests[i] = appcfg.CredentialRequest{
			Name: c.Name, Kind: c.Kind, Sites: c.Sites,
			Reason: map[string]string{defaultReasonLocale: c.Reason},
		}
		byName[c.Name] = &requests[i]
	}
	files, err := filepath.Glob(filepath.Join(chartPath, "i18n", "*", oac.ManifestFileName))
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var doc struct {
			Permission struct {
				Credentials []struct {
					Name   string `json:"name"`
					Reason string `json:"reason"`
				} `json:"credentials"`
			} `json:"permission"`
		}
		locale := filepath.Base(filepath.Dir(file))
		if err := yaml.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &doc); err != nil {
			return nil, fmt.Errorf("parse %s translation: %w", locale, err)
		}
		for _, t := range doc.Permission.Credentials {
			if r := byName[t.Name]; r != nil && t.Reason != "" {
				r.Reason[locale] = t.Reason
			}
		}
	}
	return requests, nil
}
