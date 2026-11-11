package pingroom

// Version is the version of this SDK. It is the only place the number is
// written down: the default User-Agent (pingroom-go/<Version>) and the module
// tests both read it.
const Version = "0.1.0"

// defaultUserAgent is sent on every request unless WithUserAgent overrides it.
const defaultUserAgent = "pingroom-go/" + Version
