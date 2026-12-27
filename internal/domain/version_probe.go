package domain

// The same public code covers these failures. Keep the text fixed and never
// include executable paths, arguments, process error strings or output.
const (
	VersionProbeTimeout = "The browser version check timed out. Close unused browsers and try again."
	VersionProbeStart   = "The browser version command could not start. Check the installation and executable permissions."
	VersionProbeExit    = "The browser version command exited unsuccessfully. Check the selected browser installation."
	VersionProbeFormat  = "The browser returned an unrecognized version. Check the selected browser installation."
)
