package access

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func TestDesktopBackupRoutes(t *testing.T) {
	b, err := os.ReadFile("../../../backup-server/.olares/config/cluster/deploy/access-cr-desktop-backup.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var docs []*unstructured.Unstructured
	for _, doc := range strings.Split(string(b), "\n---\n") {
		u := &unstructured.Unstructured{}
		if err := yaml.Unmarshal([]byte(doc), &u.Object); err != nil {
			t.Fatal(err)
		}
		docs = append(docs, u)
	}
	matches, err := SystemMatches(docs[0], docs[1])
	if err != nil {
		t.Fatal(err)
	}
	const id, sid = "0b0f9c1e-5a52-4f6e-9d0c-6f3f3f0e8a11", "7d1b6b52-08d9-4b57-8d3f-2a4c1d1f9b22"
	for route, methods := range map[string]string{
		"/regions":                                      "GET",
		"/plans/backup":                                 "GET POST",
		"/plans/restore":                                "GET POST",
		"/plans/restore/checkurl":                       "POST",
		"/plans/backup/" + id:                           "GET PUT POST DELETE",
		"/plans/restore/" + id:                          "GET DELETE",
		"/plans/backup/one/" + id:                       "GET",
		"/plans/restore/one/" + id:                      "GET",
		"/plans/backup/" + id + "/snapshots":            "GET POST",
		"/plans/backup/" + id + "/snapshots/" + sid:     "GET DELETE",
		"/plans/backup/" + id + "/snapshots/one/" + sid: "GET",
		"/node":                         "",
		"/plans/backup/another":         "",
		"/plans/backup/" + id + "/more": "",
	} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"} {
			path, allowed := "/apis/backup/v1"+route, false
			for _, m := range matches {
				hit := m.Path == path
				if m.PathType == "RegularExpression" {
					hit = regexp.MustCompile(m.Path).MatchString(path)
				}
				allowed = allowed || hit && m.Method == method
			}
			if want := strings.Contains(" "+methods+" ", " "+method+" "); allowed != want {
				t.Errorf("%s %s allowed=%v", method, route, allowed)
			}
		}
	}
}
