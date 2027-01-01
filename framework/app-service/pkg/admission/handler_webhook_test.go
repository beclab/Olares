package admission

import (
	"strconv"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/compute"
)

func TestHamiGPUMemoryLimit(t *testing.T) {
	const gi int64 = 1024 * 1024 * 1024

	tests := []struct {
		name      string
		req       compute.Requirement
		reserved  int64
		wantBytes int64
		wantNil   bool
	}{
		{
			name:      "reserved slice overrides limitedGpu",
			req:       compute.Requirement{RequiredGPU: gi, LimitedGPU: 24 * gi},
			reserved:  2 * gi,
			wantBytes: 2 * gi,
		},
		{
			name: "whole card keeps limitedGpu",
			req: compute.Requirement{
				RequiredGPU: 1 * gi,
				LimitedGPU:  24 * gi,
			},
			wantBytes: 24 * gi,
		},
		{
			name: "limitedGpu unset falls back to requiredGpu",
			req: compute.Requirement{
				RequiredGPU: 8 * gi,
			},
			wantBytes: 8 * gi,
		},
		{
			name:    "requiredGpu zero and limitedGpu zero returns nil",
			req:     compute.Requirement{},
			wantNil: true,
		},
		{
			name: "limitedGpu equal to requiredGpu",
			req: compute.Requirement{
				RequiredGPU: 12 * gi,
				LimitedGPU:  12 * gi,
			},
			wantBytes: 12 * gi,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hamiGPUMemoryLimit(tt.req, tt.reserved)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("hamiGPUMemoryLimit() = %q, want nil", *got)
				}
				return
			}
			if got == nil {
				t.Fatal("hamiGPUMemoryLimit() = nil, want non-nil")
			}
			want := strconv.FormatInt(tt.wantBytes/1024/1024, 10)
			if *got != want {
				t.Fatalf("hamiGPUMemoryLimit() = %q, want %q", *got, want)
			}
		})
	}
}

func TestReservedSliceMemory(t *testing.T) {
	const gi int64 = 1024 * 1024 * 1024

	tests := []struct {
		name        string
		allocations []compute.Allocation
		want        int64
	}{
		{
			name:        "no rows",
			allocations: nil,
			want:        0,
		},
		{
			name: "only whole-card rows",
			allocations: []compute.Allocation{
				{Memory: 0},
				{Memory: 0},
			},
			want: 0,
		},
		{
			name: "single slice",
			allocations: []compute.Allocation{
				{Memory: 8 * gi},
			},
			want: 8 * gi,
		},
		{
			name: "differing slices largest first",
			allocations: []compute.Allocation{
				{Memory: 16 * gi},
				{Memory: 8 * gi},
			},
			want: 8 * gi,
		},
		{
			name: "differing slices smallest first",
			allocations: []compute.Allocation{
				{Memory: 8 * gi},
				{Memory: 16 * gi},
			},
			want: 8 * gi,
		},
		{
			name: "whole-card row mixed with slice",
			allocations: []compute.Allocation{
				{Memory: 0},
				{Memory: 8 * gi},
			},
			want: 8 * gi,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reservedSliceMemory(tt.allocations); got != tt.want {
				t.Fatalf("reservedSliceMemory() = %d, want %d", got, tt.want)
			}
		})
	}
}
