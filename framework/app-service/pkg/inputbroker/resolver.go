package inputbroker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

type RouteSnapshot struct {
	SchemaVersion int               `json:"schemaVersion"`
	ValidUntil    time.Time         `json:"validUntil"`
	Routes        []RouteAssignment `json:"routes,omitempty"`
}

type RouteAssignment struct {
	SlotDeviceID string `json:"slotDeviceID"`
	PhysicalRef  string `json:"physicalRef"`
	PhysicalPath string `json:"physicalPath"`
}

type FileResolver struct {
	Path string
	Now  func() time.Time
}

func (r FileResolver) Resolve(_ context.Context, slots []*Slot) ([]Route, error) {
	data, err := os.ReadFile(r.Path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var snapshot RouteSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("decode input route snapshot: %w", err)
	}
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	if snapshot.SchemaVersion != 1 || snapshot.ValidUntil.IsZero() || !now().Before(snapshot.ValidUntil) {
		return nil, nil
	}
	slotByID := make(map[string]*Slot, len(slots))
	for _, slot := range slots {
		slotByID[slot.DeviceID] = slot
	}
	result := make([]Route, 0, len(snapshot.Routes))
	used := map[int]struct{}{}
	for _, assignment := range snapshot.Routes {
		slot := slotByID[assignment.SlotDeviceID]
		if slot == nil || assignment.PhysicalRef == "" || !strings.HasPrefix(assignment.PhysicalPath, "/dev/input/event") {
			continue
		}
		if _, exists := used[slot.Index]; exists {
			continue
		}
		used[slot.Index] = struct{}{}
		result = append(result, Route{Slot: slot, PhysicalRef: assignment.PhysicalRef, PhysicalPath: assignment.PhysicalPath})
	}
	return result, nil
}
