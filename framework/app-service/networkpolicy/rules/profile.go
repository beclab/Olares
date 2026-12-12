package rules

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"text/template/parse"
)

// Fingerprints cover executable template operations only. The policy data lives
// in the CR. Changing the template language requires review with the controller.
var reviewedProfiles = map[string]string{
	"activation-mesh":      "91f2b5be49b35aa764296aee81f97c032664583e559d7dbe7db423521d5ae7ce",
	"bfl-api-mtls":         "775588db2c49441b4da25789dcbaf79dde409b77faf36871728ef47c2d9fef86",
	"bfl-app-list-mtls":    "82db2e49c2a2495ed6b1defb6e360de9dcc99d659462159bc9aed1dae0ea23ba",
	"bfl-tenant-api-mtls":  "425111bf15f5c6cb3620c52d0524b7c171ec30301e6230345423043aa5430cb2",
	"bfl-vault-rpc-mtls":   "b7058a99ebedb8664af5cc13c3012b5b97d155cc91161cbd43d5dc30bd6dca35",
	"nonce-mesh":           "6f32a30ee3479c4ff84eb77df74b2410415eaf5e438f10784a850ccd45f344c4",
	"provider-mesh":        "1c6ca854edc1091998c5b5a85e304f4496dc3f7688614f61c48af7dd51a4f8b1",
	"system-app-frontends": "39076092a7694ec02793624fc155e79eed9a2fbdd84e784651631837eaa46bb0",
}

func IsDynamicProfile(name string) bool { return reviewedProfiles[name] != "" }

var formatVerb = regexp.MustCompile("%[sd]")

// Keep the reviewed loops, variables and operations. Administrators may change
// policy data without introducing a new function, recursive template or format width.
func profileShape(source string) (string, error) {
	if len(source) > 64<<10 {
		return "", fmt.Errorf("profile definition exceeds 64 KiB")
	}
	t := parse.New("profile")
	t.Mode = parse.SkipFuncCheck
	trees := map[string]*parse.Tree{}
	if _, err := t.Parse(source, "{{", "}}", trees); err != nil {
		return "", err
	}
	if len(trees) != 1 {
		return "", fmt.Errorf("nested profile definitions are unsupported")
	}
	var normalize func(parse.Node)
	normalize = func(n parse.Node) {
		switch v := n.(type) {
		case *parse.ListNode:
			if v != nil {
				for _, item := range v.Nodes {
					normalize(item)
				}
			}
		case *parse.ActionNode:
			normalize(v.Pipe)
		case *parse.IfNode:
			normalize(v.Pipe)
			normalize(v.List)
			normalize(v.ElseList)
		case *parse.WithNode:
			normalize(v.Pipe)
			normalize(v.List)
			normalize(v.ElseList)
		case *parse.RangeNode:
			normalize(v.Pipe)
			normalize(v.List)
			normalize(v.ElseList)
		case *parse.PipeNode:
			for _, c := range v.Cmds {
				normalize(c)
			}
		case *parse.CommandNode:
			for _, arg := range v.Args {
				normalize(arg)
			}
		case *parse.StringNode:
			// Keep nonstandard format directives verbatim. Only ordinary
			// strings and domains/paths with plain positional verbs vary.
			if !strings.Contains(formatVerb.ReplaceAllString(v.Text, ""), "%") {
				v.Quoted = strconv.Quote(strings.Join(formatVerb.FindAllString(v.Text, -1), "") + "#value")
			}
		case *parse.TextNode:
			v.Text = []byte("#yaml")
		}
	}
	normalize(t.Root)
	return t.Root.String(), nil
}

func ValidateProfile(name, definition string) error {
	got, err := profileShape(definition)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256([]byte(got))) != reviewedProfiles[name] {
		return fmt.Errorf("unreviewed operations in mesh profile %s", name)
	}
	return nil
}
