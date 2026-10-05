//go:build !darwin || ios

package desktop

import "errors"

func installNavigationBoundary(string) error {
	return errors.New("this platform has not qualified the native application navigation boundary")
}

func NavigationBoundarySmoke() error {
	return errors.New("native shell smoke is unsupported on this platform")
}
