//go:build !linux

package inputbroker

import "fmt"

func newPool(int, string) (*Pool, error) {
	return nil, fmt.Errorf("virtual input slots require Linux uinput")
}
