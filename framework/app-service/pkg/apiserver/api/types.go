package api

import (
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	imagetypes "github.com/containers/image/v5/types"
)

const (
	AppTokenKey   = "bytetrade.io/token"
	AppRepoURLKey = "bytetrade.io/repo-url"
	// AppChartURLKey / AppChartDigestKey record the exact chart reference
	// market sent with the last install or upgrade, when it sent one.
	AppChartURLKey                   = "bytetrade.io/chart-url"
	AppChartDigestKey                = "bytetrade.io/chart-digest"
	AppVersionKey                    = "bytetrade.io/chart-version"
	AppTargetChartVersionKey         = "bytetrade.io/target-chart-version"
	AppPreUpgradeConfigKey           = "bytetrade.io/pre-upgrade-config"
	AppMarketSourceKey               = constants.AppMarketSourceKey
	AppInstallSourceKey              = "bytetrade.io/install-source"
	AppUninstallAllKey               = "bytetrade.io/uninstall-all"
	AppDeleteDataKey                 = "bytetrade.io/delete-data"
	AppUpgradeEnvDigestKey           = "bytetrade.io/upgrade-env-digest"
	AppStopAllKey                    = "bytetrade.io/stop-all"
	AppResumeAllKey                  = "bytetrade.io/resume-all"
	AppStopByControllerDuePendingPod = "bytetrade.io/pending-pod"
	// AppStopReasonKey and AppStopMessageKey carry a pod-abnormal
	// suspend's reason onto the StopOp entry handler. The handler
	// copies them onto Status and the state-change event, then
	// deletes them so a later user stop stays StopRequested.
	AppStopReasonKey  = "bytetrade.io/stop-reason"
	AppStopMessageKey = "bytetrade.io/stop-message"
	AppImagesKey      = "bytetrade.io/images"
	// AppPreUpgradeStateKey records the steady ApplicationManager intent
	// (Running or Stopped) right before an UpgradeOp or ApplyEnvOp begins.
	// upgrading_app/applying_env_app read it to decide whether to scale
	// workloads back up after the helm upgrade or to land in Stopped.
	// Use SnapshotPreUpgradeState to set it: only Running/Stopped overwrite
	// the value, so a retry from UpgradeFailed cannot forget that the app
	// was Stopped and incorrectly pull pods back up.
	AppPreUpgradeStateKey = "bytetrade.io/pre-upgrade-state"
)

const (
	CodeSuccess int32 = 200
)

// Response represents the code for response.
type Response struct {
	Code int32 `json:"code"`
}

// InstallationResponse represents the response for installation.
type InstallationResponse struct {
	Response
	Data InstallationResponseData `json:"data"`
}

// InstallationResponseData represents the installation response uid.
type InstallationResponseData struct {
	UID  string `json:"uid"`
	OpID string `json:"opID"`
}

// DependenciesRespData represents the dependencies of an application.
type DependenciesRespData struct {
	Name    string `yaml:"name" json:"name"`
	Version string `yaml:"version" json:"version"`
	// dependency type: system, application.
	Type string `yaml:"type" json:"type"`
}

// DependenciesResp represents the response for application dependencies.
type DependenciesResp struct {
	Response
	Data []DependenciesRespData `json:"data"`
}

// ReleaseUpgradeResponse represents a response for a release upgrade operation.
type ReleaseUpgradeResponse struct {
	Response
	Data ReleaseUpgradeResponseData `json:"data"`
}

// ReleaseUpgradeResponseData represents a response uid for a release upgrade operation.
type ReleaseUpgradeResponseData struct {
	UID string `json:"uid"`
}

// ReleaseVersionResponse represents a response for retrieving release version.
type ReleaseVersionResponse struct {
	Response
	Data ReleaseVersionData `json:"data"`
}

// ReleaseVersionData contains release version.
type ReleaseVersionData struct {
	Version string `json:"version"`
}

type UserAppsResponse struct {
	Response
	Data UserAppsStatusRespData `json:"data"`
}

type UserAppsStatusRespData struct {
	User   string        `json:"user"`
	Status string        `json:"status"`
	Ports  UserAppsPorts `json:"ports"`
	Error  string        `json:"error"`
}

type UserAppsPorts struct {
	Desktop int32 `json:"desktop"`
	Wizard  int32 `json:"wizard"`
}

// RequirementResp represents a response for application requirement.
type RequirementResp struct {
	Response
	Resource string `json:"resource"`
	Message  string `json:"message"`
	Reason   string `json:"reason"`
}

// AppSource describe the source of an application, recommend,model,agent
type AppSource string

const (
	// Market deployed from market.
	Market AppSource = "market"
	// Custom deployed from upload chart by user.
	Custom AppSource = "custom"
	// DevBox deployed from devbox.
	DevBox AppSource = "devbox"
	// System deployed from system.
	System AppSource = "system"
	// Unknown means the source is unknown.
	Unknown AppSource = "unknown"
)

func (as AppSource) String() string {
	return string(as)
}

// UpgradeRequest represents a request to upgrade an application.
type UpgradeRequest struct {
	CfgURL  string    `json:"cfgURL,omitempty"`
	RepoURL string    `json:"repoURL"`
	Version string    `json:"version"`
	Source  AppSource `json:"source"`
	// ChartURL (relative to RepoURL) and ChartDigest ("sha256:<hex>") name
	// the exact package to install; sent by market builds that know them.
	ChartURL    string `json:"chartUrl,omitempty"`
	ChartDigest string `json:"chartDigest,omitempty"`
}

// InstallRequest represents a request to install an application.
type InstallRequest struct {
	Dev             bool                    `json:"devMode"`
	RepoURL         string                  `json:"repoUrl"`
	CfgURL          string                  `json:"cfgUrl"`
	Source          AppSource               `json:"source"`
	Images          []Image                 `json:"images"`
	Envs            []sysv1alpha1.AppEnvVar `json:"envs"`
	RawAppName      string                  `json:"rawAppName"`
	Title           string                  `json:"title"`
	Entrances       []EntranceClone         `json:"entrances"`
	SelectedGpuType string                  `json:"selectedGpuType"`
	// SelectedGpuTypes chooses a mode per GPU consumer, keyed by workload,
	// for apps declaring workload accelerators.
	SelectedGpuTypes map[string]string `json:"selectedGpuTypes,omitempty"`
	TemplateClone    bool              `json:"templateClone"`
	// Version, ChartURL and ChartDigest name the exact package market
	// rendered. They are honoured only together and only for non-clone
	// installs; otherwise the chart is resolved from RepoURL's index.
	Version     string `json:"version,omitempty"`
	ChartURL    string `json:"chartUrl,omitempty"`
	ChartDigest string `json:"chartDigest,omitempty"`
}

// HasChartRef reports whether the request carries a usable exact chart
// reference.
func (r *InstallRequest) HasChartRef() bool {
	return r.RawAppName == "" && r.Version != "" && r.ChartURL != "" && r.ChartDigest != ""
}

type Image struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// UninstallRequest represents a request to uninstall an application.
type UninstallRequest struct {
	All        bool `json:"all"`
	DeleteData bool `json:"deleteData"`
}

// StopRequest represents a request to stop an application.
type StopRequest struct {
	All bool `json:"all"`
}

type ManifestRenderRequest struct {
	Content string `json:"content"`
}

type ManifestRenderResponse struct {
	Response
	Data ManifestRenderRespData `json:"data"`
}
type ManifestRenderRespData struct {
	Content string `json:"content"`
}

type AdminUsernameResponse struct {
	Response
	Data AdminUsernameRespData `json:"data"`
}

type AdminUsernameRespData struct {
	Username string `json:"username"`
}

type AdminListResponse struct {
	Response
	Data []string `json:"data"`
}

// ResponseWithMsg represents  a response with an additional message.
type ResponseWithMsg struct {
	Response
	Message string `json:"message"`
}

type ImageInfoRequest struct {
	AppName string      `json:"name"`
	Images  []ImageInfo `json:"images"`
}
type ImageInfo struct {
	ImageName string        `json:"name"`
	InfoV2    []ImageInfoV2 `json:"image_info_v2"`
}

type ImageInfoV2 struct {
	Tag           string                         `json:"Tag"`
	Created       string                         `json:"Created"`
	DockerVersion string                         `json:"DockerVersion"`
	Labels        map[string]string              `json:"Labels"`
	Architecture  string                         `json:"Architecture"`
	Variant       string                         `json:"Variant"`
	Os            string                         `json:"Os"`
	Layers        []string                       `json:"Layers"` // Array of layer digests
	LayersData    []imagetypes.ImageInspectLayer `json:"LayersData"`
	Env           []string                       `json:"Env"`
	Author        string                         `json:"Author"`
}

var (
	CheckTypeAppEnv                     = "appenv"
	CheckTypeAppEntrance                = "appEntrance"
	CheckTypeComputeModeSelect          = "computeModeSelect"
	CheckTypeComputeBindingRequired     = "computeBindingRequired"
	CheckTypeComputeBindingUnavailable  = "computeBindingUnavailable"
	CheckTypeComputeDeviceSwitchBlocked = "computeDeviceSwitchBlocked"
)

type FailedCheckResponse struct {
	Code int                     `json:"code"`
	Data FailedCheckResponseData `json:"data"`
}

type FailedCheckResponseData struct {
	Type string `json:"type"`
	Data any    `json:",inline"`
}

type AppEnvCheckResult struct {
	MissingValues []sysv1alpha1.AppEnvVar `json:"missingValues"`
	MissingRefs   []sysv1alpha1.AppEnvVar `json:"missingRefs"`
	InvalidValues []sysv1alpha1.AppEnvVar `json:"invalidValues"`
}

type CanDeployResponse struct {
	Response
	Data CanDeployResponseData `json:"data"`
}

type CanDeployResponseData struct {
	CanOp bool `json:"canOp"`
}

type NodeInfo struct {
	CudaVersion string    `json:"cudaVersion"`
	CPU         []CPUInfo `json:"cpu"`
	Memory      MemInfo   `json:"memory"`
	GPUS        []GPUInfo `json:"gpus"`
}

type CPUInfo struct {
	CoreNumber int    `json:"coreNumber"`
	Arch       string `json:"arch"`
	Frequency  int    `json:"frequency"`
	Model      string `json:"model"`
	ModelName  string `json:"modelName"`
	Vendor     string `json:"vendor"`
}

type MemInfo struct {
	Total int64 `json:"total"`
}

type GPUInfo struct {
	Vendor       string `json:"vendor"`
	Architecture string `json:"arch"`
	Model        string `json:"model"`
	Memory       int64  `json:"memory"`
	ModelName    string `json:"modelName"`
}

type EntranceClone struct {
	Name    string `json:"name,omitempty"`
	Title   string `json:"title"`
	Message string `json:"message,omitempty"`
}

type AppTitle struct {
	Title   string `json:"title"`
	IsValid bool   `json:"isValid"`
	Message string `json:"message"`
}

type AppEntranceCheckResult struct {
	MissingValues   []EntranceClone `json:"missingValues"`
	InvalidValues   []EntranceClone `json:"invalidValues"`
	TitleValidation AppTitle        `json:"titleValidation"`
}
