package disableappoverlaygateway

type Param struct {
	AppID string
	User  string
	// Restart recreates the application's pods, which is when the setting
	// takes effect.
	Restart bool
}
