package core

// The machines contract, machines.v1: transport (run a command on a machine)
// separate from discovery (list machines). One out-of-process program per
// transport or discovery source (ssh, rex, tailscale, or any third party)
// behind the same verbs. See docs/machines-contract.md.
//
// Transport adapters claim `exec`; discovery adapters claim `machines`.
// An adapter may claim both, but neither verb implies the other: a transport
// without discovery works, and discovery without a transport only lists.
// Additive only within api_version 1: new optional keys, new verbs, new
// capability flags and new open-set string values; unknown keys and values
// are ignored.

// MachinesAPIVersion is the only api_version this client reads.
const MachinesAPIVersion = 1

// MachinesVersion is the answer to `version --json`.
type MachinesVersion struct {
	Version      string               `json:"version"`
	APIVersion   int                  `json:"api_version"`
	Capabilities MachinesCapabilities `json:"capabilities,omitempty"`
	// SchemaVersion is 1 when the adapter sends it.
	SchemaVersion int `json:"schema_version,omitempty"`
}

// MachinesCapabilities says which verbs an adapter offers. Omitted means
// false, except ReadOnly which defaults to true. A missing verb is hidden by
// the caller, never an error.
type MachinesCapabilities struct {
	Exec      bool  `json:"exec,omitempty"`
	Machines  bool  `json:"machines,omitempty"`
	Discovery bool  `json:"discovery,omitempty"`
	ReadOnly  *bool `json:"read_only,omitempty"`
}

// Has reports whether cap is offered.
func (c MachinesCapabilities) Has(cap string) bool {
	switch cap {
	case "exec":
		return c.Exec
	case "machines":
		return c.Machines
	case "discovery":
		return c.Discovery
	case "read_only":
		return c.ReadOnly == nil || *c.ReadOnly
	}
	return false
}

// MachinesDoc is the answer to `machines --json`: the discovery verb.
// SkippedMobile counts online mobile/appliance peers filtered out unless
// the caller passed --include-mobile.
type MachinesDoc struct {
	SchemaVersion int       `json:"schema_version"`
	Machines      []Machine  `json:"machines"`
	SkippedMobile int      `json:"skipped_mobile,omitempty"`
}

// Machine is one discovered machine. Name is the host name (never a URL);
// DNSName is the fully qualified name with no trailing dot, empty when the
// source has none; IPs are the addresses the source reports, in source
// order; Source names the discovery source (e.g. "tailscale").
type Machine struct {
	Name     string   `json:"name"`
	DNSName  string  `json:"dns_name,omitempty"`
	IPs      []string `json:"ips,omitempty"`
	Online   bool    `json:"online"`
	OS       string  `json:"os,omitempty"`
	Source   string  `json:"source,omitempty"`
}

// MachineExecDoc is the answer to `exec <host> -- <argv...> --json`: one
// command run on one machine. Exit is the remote command's exit status
// (127 when the transport could not run it at all); Stdout and Stderr are
// the remote command's output, verbatim.
type MachineExecDoc struct {
	SchemaVersion int      `json:"schema_version"`
	Host           string   `json:"host"`
	Argv           []string `json:"argv"`
	Exit           int     `json:"exit"`
	Stdout         string  `json:"stdout"`
	Stderr         string  `json:"stderr"`
	DurationMS     int64    `json:"duration_ms"`
}
