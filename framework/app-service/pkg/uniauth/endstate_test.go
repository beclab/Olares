package uniauth

import "testing"

func TestFixedHTTPMeshPosture(t *testing.T) {
	if HTTPMeshWave != 4 {
		t.Fatalf("wave=%d", HTTPMeshWave)
	}
}
