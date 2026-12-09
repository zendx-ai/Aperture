//go:build !darwin || ios

package desktop

func notificationBundleIdentifier() string { return "" }
