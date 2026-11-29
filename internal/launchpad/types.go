package launchpad

import "time"

const (
	SchemaVersion         = 1
	ControllerKeyBaseName = "id_ed25519_ssh_launchpad"
)

var Version = "1.0.0"

type Stage string

const (
	StageCheck    Stage = "check"
	StagePlan     Stage = "plan"
	StageApply    Stage = "apply"
	StageVerify   Stage = "verify"
	StageRollback Stage = "rollback"
	StageRevoke   Stage = "revoke"
	StageJoin     Stage = "join"
)

type Platform string

const (
	PlatformAuto    Platform = "auto"
	PlatformWindows Platform = "windows"
	PlatformLinux   Platform = "linux"
	PlatformMacOS   Platform = "macos"
	PlatformWSL     Platform = "wsl"
)

type Risk string

const (
	RiskLow      Risk = "low"
	RiskMedium   Risk = "medium"
	RiskHigh     Risk = "high"
	RiskCritical Risk = "critical"
)

type Profile struct {
	SchemaVersion int               `json:"schemaVersion" yaml:"schemaVersion"`
	Name          string            `json:"name" yaml:"name"`
	Target        TargetProfile     `json:"target" yaml:"target"`
	SSH           SSHProfile        `json:"ssh" yaml:"ssh"`
	Transport     TransportProfile  `json:"transport" yaml:"transport"`
	Exposure      ExposureProfile   `json:"exposure" yaml:"exposure"`
	Download      DownloadProfile   `json:"download" yaml:"download"`
	Safety        SafetyProfile     `json:"safety" yaml:"safety"`
	Advanced      AdvancedProfile   `json:"advanced" yaml:"advanced"`
	Labels        map[string]string `json:"labels" yaml:"labels,omitempty"`
	Components    []string          `json:"components" yaml:"components"`
	sessionID     string
}

type TargetProfile struct {
	Platform Platform `json:"platform" yaml:"platform"`
	WSL      bool     `json:"wsl,omitempty" yaml:"wsl,omitempty"`
}

type AdminAccessMode string

const (
	AdminTargetUserOnly AdminAccessMode = "target-user-only"
	AdminShared         AdminAccessMode = "administrators-shared"
)

type FirewallPolicy string

const (
	FirewallStrict       FirewallPolicy = "strict"
	FirewallScopedAssist FirewallPolicy = "scoped-assist"
	FirewallNone         FirewallPolicy = "none"
)

type FirewallConfidence string

const (
	FirewallStrictScoped           FirewallConfidence = "strict_scoped"
	FirewallScopedForeignPreserved FirewallConfidence = "scoped_rule_only_foreign_preserved"
	FirewallUnmanaged              FirewallConfidence = "unmanaged_by_request"
)

type SSHProfile struct {
	AdminAccessMode        AdminAccessMode `json:"adminAccessMode,omitempty" yaml:"adminAccessMode,omitempty"`
	Enabled                bool            `json:"enabled" yaml:"enabled"`
	Port                   int             `json:"port" yaml:"port"`
	PublicKeys             []string        `json:"publicKeys" yaml:"publicKeys,omitempty"`
	PasswordAuthentication bool            `json:"passwordAuthentication" yaml:"passwordAuthentication"`
}

type TransportProfile struct {
	Mode    string `json:"mode" yaml:"mode"`
	Install bool   `json:"install" yaml:"install"`
	// AuthKey optionally joins the tailnet unattended during Apply. It is a
	// secret: it never appears in plans, journals, reports, or exported
	// profiles, and an elevation request is consumed before Apply. See
	// docs/threat-model.md.
	AuthKey         string `json:"authKey,omitempty" yaml:"authKey,omitempty"`
	ExpectedTailnet string `json:"expectedTailnet,omitempty" yaml:"expectedTailnet,omitempty"`
}

type ExposureProfile struct {
	FirewallPolicy FirewallPolicy `json:"firewallPolicy,omitempty" yaml:"firewallPolicy,omitempty"`
	Mode           string         `json:"mode" yaml:"mode"`
	CustomCIDRs    []string       `json:"customCidrs" yaml:"customCidrs,omitempty"`
}

type DownloadProfile struct {
	Strategy        string `json:"strategy" yaml:"strategy"`
	MirrorBaseURL   string `json:"mirrorBaseUrl,omitempty" yaml:"mirrorBaseUrl,omitempty"`
	ProxyURL        string `json:"proxyUrl,omitempty" yaml:"proxyUrl,omitempty"`
	OfflineBundle   string `json:"offlineBundle,omitempty" yaml:"offlineBundle,omitempty"`
	OfflineSHA256   string `json:"offlineSha256,omitempty" yaml:"offlineSha256,omitempty"`
	OfflineDir      string `json:"offlineDir,omitempty" yaml:"offlineDir,omitempty"`
	OpenSSHProvider string `json:"openSshProvider,omitempty" yaml:"openSshProvider,omitempty"`
	CacheDir        string `json:"cacheDir,omitempty" yaml:"cacheDir,omitempty"`
	Retries         int    `json:"retries" yaml:"retries"`
}

type SafetyProfile struct {
	ConfirmHighRisk      bool `json:"confirmHighRisk" yaml:"confirmHighRisk"`
	PreventSelfCut       bool `json:"preventSelfCut" yaml:"preventSelfCut"`
	ScheduledDelaySecond int  `json:"scheduledDelaySeconds" yaml:"scheduledDelaySeconds"`
	AutoRollback         bool `json:"autoRollback" yaml:"autoRollback"`
}

type AdvancedProfile struct {
	WindowsSSHService string `json:"windowsSshService,omitempty" yaml:"windowsSshService,omitempty"`
	LinuxSSHService   string `json:"linuxSshService,omitempty" yaml:"linuxSshService,omitempty"`
	MacOSSSHLabel     string `json:"macosSshLabel,omitempty" yaml:"macosSshLabel,omitempty"`
	StateDir          string `json:"stateDir,omitempty" yaml:"stateDir,omitempty"`
}

type Snapshot struct {
	Timestamp                       time.Time    `json:"timestamp"`
	Platform                        Platform     `json:"platform"`
	Arch                            string       `json:"arch"`
	Hostname                        string       `json:"hostname"`
	TargetUser                      string       `json:"targetUser,omitempty"`
	TargetUserIsAdmin               bool         `json:"targetUserIsAdmin"`
	IsAdministrator                 bool         `json:"isAdministrator"`
	SessionTransport                string       `json:"sessionTransport"`
	PackageManager                  string       `json:"packageManager,omitempty"`
	SSHClient                       Capability   `json:"sshClient"`
	SSHServer                       Capability   `json:"sshServer"`
	SSHService                      ServiceState `json:"sshService"`
	SSHPort                         int          `json:"sshPort,omitempty"`
	SSHPorts                        []int        `json:"sshPorts,omitempty"`
	SSHPolicyError                  string       `json:"sshPolicyError,omitempty"`
	SSHPolicyNotInitialized         bool         `json:"sshPolicyNotInitialized,omitempty"`
	SSHAdminScopeDrift              bool         `json:"sshAdminScopeDrift,omitempty"`
	HostKeys                        []HostKey    `json:"hostKeys,omitempty"`
	systemdBooted                   bool
	tailscaledInactive              bool
	tailscalePackageAvailable       bool // Local native package candidate evidence; never supplied by a profile.
	windowsTarget                   *resolvedWindowsTarget
	selinuxPortError                string
	selinuxValidatedPort            int
	windowsStockAdminMatch          bool
	windowsManagedAdminTarget       string
	SSHConfigValid                  bool           `json:"sshConfigValid"`
	SSHAuthenticationChecked        bool           `json:"sshAuthenticationChecked"`
	SSHPasswordAuthentication       bool           `json:"sshPasswordAuthentication"`
	SSHKbdInteractiveAuthentication bool           `json:"sshKbdInteractiveAuthentication"`
	SSHPubkeyAuthentication         bool           `json:"sshPubkeyAuthentication"`
	SSHAuthorizedKeysFileChecked    bool           `json:"sshAuthorizedKeysFileChecked"`
	SSHAuthorizedKeysFile           string         `json:"sshAuthorizedKeysFile,omitempty"`
	AuthorizedKeysChecked           bool           `json:"authorizedKeysChecked"`
	AuthorizedKeysMatch             bool           `json:"authorizedKeysMatch"`
	AuthorizedKeysCount             int            `json:"authorizedKeysCount"`
	Firewall                        FirewallState  `json:"firewall"`
	Tailscale                       TransportState `json:"tailscale"`
	Network                         NetworkState   `json:"network"`
	PlatformDetails                 map[string]any `json:"platformDetails,omitempty"`
	Warnings                        []string       `json:"warnings,omitempty"`
	ProbeErrors                     []string       `json:"probeErrors,omitempty"`
	firewallReadLimited             bool           // A firewall command failed before returning an inventory.
	sshPolicyAccessDenied           bool
}

type Capability struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	// BinaryExists records whether the backing executable is actually present
	// on disk. nil means the platform probe does not track it. Windows sets it
	// explicitly: antivirus software can quarantine sshd.exe while the service
	// registration and the Windows capability state still report installed.
	BinaryExists *bool `json:"binaryExists,omitempty"`
}

type ServiceState struct {
	Name             string `json:"name,omitempty"`
	Installed        bool   `json:"installed"`
	Running          bool   `json:"running"`
	StartPolicy      string `json:"startPolicy,omitempty"`
	PathName         string `json:"pathName,omitempty"`
	ConfigPath       string `json:"configPath,omitempty"`
	ProcessID        int    `json:"processId,omitempty"`
	ListenerChecked  bool   `json:"listenerChecked,omitempty"`
	ListenerConflict bool   `json:"listenerConflict,omitempty"`
	ListenerOwned    bool   `json:"listenerOwned,omitempty"`
	BindingError     string `json:"bindingError,omitempty"`
}

type FirewallRuleEvidence struct {
	Name         string `json:"name"`
	DisplayName  string `json:"displayName,omitempty"`
	Scope        string `json:"scope,omitempty"`
	ExactPort    bool   `json:"exactPort,omitempty"`
	Program      string `json:"program,omitempty"`
	Package      string `json:"package,omitempty"`
	Service      string `json:"service,omitempty"`
	Protocol     string `json:"protocol,omitempty"`
	LocalPort    string `json:"localPort,omitempty"`
	PolicySource string `json:"policySource,omitempty"`
	Leftover     bool   `json:"managedLeftover,omitempty"`
}

type FirewallState struct {
	Checked              bool                   `json:"checked"`
	Enabled              bool                   `json:"enabled"`
	Provider             string                 `json:"provider,omitempty"`
	Ports                []int                  `json:"ports,omitempty"`
	Scopes               []string               `json:"scopes,omitempty"`
	ManagedScopes        []string               `json:"managedScopes,omitempty"`
	ForeignScopes        []string               `json:"foreignScopes,omitempty"`
	ManagedConflict      bool                   `json:"managedConflict,omitempty"`
	Inventory            []FirewallRuleEvidence `json:"inventory,omitempty"`
	InventoryError       string                 `json:"inventoryError,omitempty"`
	PartialScopes        []string               `json:"partialScopes,omitempty"`
	BroadExposure        bool                   `json:"broadExposure"`
	ConflictingRules     []string               `json:"conflictingRules,omitempty"`
	UnresolvedBroadRules []string               `json:"unresolvedBroadRules,omitempty"`
	PortRangeRules       []string               `json:"portRangeRules,omitempty"`
	ThirdPartyBroadRules []string               `json:"thirdPartyBroadRules,omitempty"`
	StaleManagedRules    []string               `json:"staleManagedRules,omitempty"`
}

type TransportState struct {
	Installed      bool   `json:"installed"`
	Online         bool   `json:"online"`
	IP             string `json:"ip,omitempty"`
	State          string `json:"state,omitempty"`
	Tailnet        string `json:"tailnet,omitempty"`
	MagicDNSSuffix string `json:"magicDnsSuffix,omitempty"`
	NodeID         string `json:"nodeId,omitempty"`
}

type NetworkState struct {
	GitHubDNS    bool     `json:"githubDns"`
	TailscaleDNS bool     `json:"tailscaleDns"`
	ProxySet     bool     `json:"proxySet"`
	LANIPs       []string `json:"lanIps,omitempty"`
	LANScopes    []string `json:"lanScopes,omitempty"`
}

type Action struct {
	ID                string            `json:"id"`
	Operation         string            `json:"operation"`
	Layer             string            `json:"layer"`
	Risk              Risk              `json:"risk"`
	Summary           string            `json:"summary"`
	Reason            string            `json:"reason"`
	Mutating          bool              `json:"mutating"`
	RequiresElevation bool              `json:"requiresElevation"`
	SelfCutRisk       bool              `json:"selfCutRisk"`
	Reversible        bool              `json:"reversible"`
	Command           []string          `json:"command,omitempty"`
	RollbackCommand   []string          `json:"rollbackCommand,omitempty"`
	Params            map[string]string `json:"params,omitempty"`
}

type Plan struct {
	Timestamp   time.Time `json:"timestamp"`
	Digest      string    `json:"digest"`
	ProfileName string    `json:"profileName"`
	Platform    Platform  `json:"platform"`
	ReadOnly    bool      `json:"readOnly"`
	NoChanges   bool      `json:"noChanges"`
	// Bound into the digest: a standard-user review cannot authorize an elevated Apply.
	ReviewedWithElevation    bool         `json:"reviewedWithElevation,omitempty"`
	RequiresPrivilegedReview bool         `json:"requiresPrivilegedReview,omitempty"`
	HighestRisk              Risk         `json:"highestRisk"`
	SelfCutDetected          bool         `json:"selfCutDetected"`
	Actions                  []Action     `json:"actions"`
	Warnings                 []string     `json:"warnings,omitempty"`
	Blockers                 []string     `json:"blockers,omitempty"`
	Session                  *PlanSession `json:"session,omitempty"`
}

type PlanSession struct {
	ID              string `json:"id"`
	TargetUser      string `json:"targetUser"`
	TargetSID       string `json:"targetSid,omitempty"`
	SSHDRunning     bool   `json:"sshdRunning"`
	SSHDStartPolicy string `json:"sshdStartPolicy,omitempty"`
}

type Event struct {
	Timestamp time.Time `json:"timestamp"`
	Stage     Stage     `json:"stage"`
	ActionID  string    `json:"actionId,omitempty"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
}

type ActionResult struct {
	ActionID       string    `json:"actionId"`
	Status         string    `json:"status"`
	Started        time.Time `json:"started"`
	Finished       time.Time `json:"finished"`
	Output         string    `json:"output,omitempty"`
	Error          string    `json:"error,omitempty"`
	RebootRequired bool      `json:"rebootRequired,omitempty"`
}

// FailureReason is optional diagnostic metadata. Exit codes and schema version
// remain stable; clients must not infer a reason from English error prose.
type FailureReason string

const (
	ReasonInvalidProfile       FailureReason = "invalid_profile"
	ReasonProbeFailed          FailureReason = "probe_failed"
	ReasonConfirmationRequired FailureReason = "confirmation_required"
	ReasonPlanChanged          FailureReason = "plan_changed"
	ReasonMutationBusy         FailureReason = "mutation_busy"
	ReasonElevationRequired    FailureReason = "elevation_required"
	ReasonSelfCutBlocked       FailureReason = "self_cut_blocked"
	ReasonUnsupported          FailureReason = "unsupported"
	ReasonExecutionFailed      FailureReason = "execution_failed"
	ReasonDownloadFailed       FailureReason = "download_failed"
	ReasonVerificationFailed   FailureReason = "verification_failed"
	ReasonRollbackFailed       FailureReason = "rollback_failed"
	ReasonRevokeFailed         FailureReason = "revoke_failed"
	ReasonNeedsHumanAction     FailureReason = "needs_human_action"
)

type Report struct {
	SchemaVersion      int                `json:"schemaVersion"`
	Version            string             `json:"version"`
	ID                 string             `json:"id"`
	Stage              Stage              `json:"stage"`
	Started            time.Time          `json:"started"`
	Finished           time.Time          `json:"finished"`
	Success            bool               `json:"success"`
	ExitCode           int                `json:"exitCode"`
	ProfileName        string             `json:"profileName"`
	Snapshot           *Snapshot          `json:"snapshot,omitempty"`
	Plan               *Plan              `json:"plan,omitempty"`
	Results            []ActionResult     `json:"results,omitempty"`
	Events             []Event            `json:"events,omitempty"`
	JournalPath        string             `json:"journalPath,omitempty"`
	Warnings           []string           `json:"warnings,omitempty"`
	Error              string             `json:"error,omitempty"`
	ReasonCode         FailureReason      `json:"reasonCode,omitempty"`
	FirewallConfidence FirewallConfidence `json:"firewallConfidence,omitempty"`
	Connection         *ConnectionInfo    `json:"connection,omitempty"`
	HumanAction        *HumanAction       `json:"humanAction,omitempty"`
	SessionID          string             `json:"sessionId,omitempty"`
	ManifestPath       string             `json:"manifestPath,omitempty"`
	FeedbackPath       string             `json:"feedbackPath,omitempty"`
	PendingLogout      bool               `json:"pendingLogout,omitempty"`
	SessionTransport   *TransportState    `json:"sessionTransport,omitempty"`
}

type Journal struct {
	SchemaVersion int            `json:"schemaVersion"`
	Digest        string         `json:"digest,omitempty"`
	ID            string         `json:"id"`
	Created       time.Time      `json:"created"`
	ProfileName   string         `json:"profileName"`
	Status        string         `json:"status"`
	WriteAhead    bool           `json:"writeAhead,omitempty"`
	Actions       []Action       `json:"actions"`
	Results       []ActionResult `json:"results"`
}

type ApplyOptions struct {
	Confirmed          bool
	ExpectedPlanDigest string
	AllowSelfCut       bool
	ScheduleRisky      bool
	AutoRollback       bool
	JournalDir         string
	ExternalVerify     string
	NonInteractive     bool
	WaitHuman          time.Duration
	SessionID          string
}

type EventSink func(Event)

const (
	ExitOK                   = 0
	ExitInvalidProfile       = 2
	ExitVerificationFailed   = 3
	ExitNeedsElevation       = 4
	ExitConfirmationRequired = 5
	ExitSelfCutBlocked       = 6
	ExitPartialFailure       = 7
	ExitDownloadFailure      = 8
	ExitUnsupported          = 9
	ExitNeedsHumanAction     = 10
)
