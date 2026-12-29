package meshinagent

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBearerAuthorization(t *testing.T) {
	js := strings.Replace(BearerJS(), "var fs = require('fs');", `
 let token='caller', content='# olares-shared-hosts-v1\nnotes.example\n';
 const fs={readFileSync:p=>p.endsWith('/token')?token:content};`, 1)
	js = strings.Split(js, "export default")[0] + `
 for(const [host,want] of [['notes.example','caller'],['NOTES.EXAMPLE:80','caller'],['other.example',''],['notes.example:443','']]){
 const r={headersIn:{host},variables:{}};
 if(callerJwt(r)!==want)throw Error('wrong host');
 r.variables.mesh_in_caller_jwt=callerJwt(r);
 if(authDeny(r)!=='0')throw Error('unexpected deny');
 }
 token='';
 if(authDeny({headersIn:{host:'notes.example'},variables:{}})!=='1')throw Error('missing token accepted');
 if(Object.keys(parseHosts('notes.example\n')).length)throw Error('legacy list accepted');
 `
	if out, err := exec.Command("node", "-e", js).CombinedOutput(); err != nil {
		t.Fatalf("JS regression: %v %.200s", err, out)
	}
}
