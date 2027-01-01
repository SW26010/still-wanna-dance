package console

import (
	"errors"
	"net/http"
	"strconv"

	"still-wanna-dance/internal/applog"
	"still-wanna-dance/internal/cacheproxy"
	"still-wanna-dance/internal/desktop"
	"still-wanna-dance/internal/upstreamrequest"
	"still-wanna-dance/internal/upstreamstate"
)

type hostsResponse struct {
	HostsStatus
	ReadFailed bool `json:"readFailed,omitempty"`
}

type consoleStatusResponse struct {
	Running               bool                         `json:"running"`
	Settings              Settings                     `json:"settings"`
	ActiveSettings        Settings                     `json:"activeSettings"`
	RestartRequired       bool                         `json:"restartRequired"`
	Hosts                 hostsResponse                `json:"hosts"`
	GameResolution        *gameResolution              `json:"gameResolution,omitempty"`
	MissingGameRequest    bool                         `json:"missingGameRequest,omitempty"`
	PortOK                bool                         `json:"portOK"`
	CDNError              string                       `json:"cdnError"`
	StorageError          string                       `json:"storageError,omitempty"`
	StorageConfirmation   string                       `json:"storageConfirmation,omitempty"`
	StorageIssues         map[string]storageFieldIssue `json:"storageIssues,omitempty"`
	WorkError             string                       `json:"workError,omitempty"`
	FileLogError          string                       `json:"fileLogError,omitempty"`
	VRCXImportAvailable   bool                         `json:"vrcxImportAvailable"`
	VideoImportSuggested  bool                         `json:"videoImportSuggested"`
	ProxyModeMigrated     bool                         `json:"proxyModeMigrated,omitempty"`
	ActionErrors          map[string]string            `json:"actionErrors"`
	Batch                 Batch                        `json:"batch"`
	Import                ImportStatus                 `json:"import"`
	PortOwner             *desktop.Owner               `json:"portOwner,omitempty"`
	Queue                 QueueStatus                  `json:"queue"`
	LastBatch             Batch                        `json:"lastBatch"`
	HTTPSPortOK           bool                         `json:"httpsPortOK"`
	HTTPSPortOwner        *desktop.Owner               `json:"httpsPortOwner,omitempty"`
	SOCKS5PasswordSet     bool                         `json:"socks5PasswordSet"`
	SOCKS5CredentialError string                       `json:"socks5CredentialError,omitempty"`
	SOCKS5Service         *socks5ServiceStatus         `json:"socks5Service,omitempty"`
	ProxyNodes            *proxyNodeStatus             `json:"proxyNodes,omitempty"`
	Activation            Activation                   `json:"activation"`
	DefaultLogDir         string                       `json:"defaultLogDir"`
	DefaultDatabasePath   string                       `json:"defaultDatabasePath"`
	DefaultVideoDir       string                       `json:"defaultVideoDir"`
	DefaultBlockCacheDir  string                       `json:"defaultBlockCacheDir"`
	PortableDir           string                       `json:"portableDir"`
	CatalogSync           catalogSyncStatus            `json:"catalogSync"`
	UpstreamMonitor       *networkStatus               `json:"upstreamMonitor,omitempty"`
	Update                updateStatus                 `json:"update"`

	DownloadRoutes []cacheproxy.RouteObservation `json:"downloadRoutes,omitempty"`
}

type networkStatus struct {
	upstreamstate.Status
	SourcesByRoute map[string][]upstreamrequest.ResourceSource `json:"sourcesByRoute,omitempty"`
}

// appendCandidateResultsLocked shares one source list per operation and route across
// its channels. Move those lists out of the rows of this response only.
func (s *networkStatus) groupSources() {
	for i := range s.Results {
		row := &s.Results[i]
		if len(row.Sources) == 0 {
			continue
		}
		if s.SourcesByRoute == nil {
			s.SourcesByRoute = make(map[string][]upstreamrequest.ResourceSource)
		}
		s.SourcesByRoute[string(row.Operation)+"/"+row.Route] = row.Sources
		row.Sources = nil
	}
}

func (c *Console) serveStatus(w http.ResponseWriter, r *http.Request) {
	hosts := c.editor.hosts.status()
	c.mu.Lock()
	// Only compare an existing mapping. Activation also checks the address
	// it would write, which can differ from a running legacy listener.
	if hosts.Ready {
		hosts = hosts.forGateway(c.videoListener)
	}
	running := c.httpServer != nil
	saved := c.editor.snapshot()
	result := consoleStatusResponse{
		Running: running, Settings: saved, ActiveSettings: c.settings,
		Hosts:                hostsResponse{HostsStatus: hosts, ReadFailed: hosts.readErr != nil},
		GameResolution:       c.gameResolution,
		MissingGameRequest:   running && c.activation.Phase == "waiting" && c.activation.requestTimedOut && c.activation.FirstRequest.IsZero(),
		RestartRequired:      saved != c.settings,
		VideoImportSuggested: c.videoImportSuggestion,
		ProxyModeMigrated:    c.proxyModeMigrated,
		PortOK:               running, HTTPSPortOK: running, CDNError: c.cdnError,
		Import: c.importStatus, Batch: c.batch.summary(), Queue: c.queue.snapshot(), LastBatch: c.lastBatch.summary(),
		SOCKS5PasswordSet:     saved.SOCKS5Password != "",
		SOCKS5CredentialError: saved.proxySecretError,
		SOCKS5Service:         c.socks5ServiceSnapshotLocked(),
		ProxyNodes:            c.proxyNodesStatusLocked(),
		Activation:            c.activation, DefaultLogDir: defaultLogDir(),
		DefaultDatabasePath: c.editor.defaultDatabasePath(), DefaultVideoDir: c.editor.defaultVideoDir(), DefaultBlockCacheDir: defaultBlockCacheDir(c.identity.Executable), PortableDir: c.editor.portableDir(),
		CatalogSync: c.catalogSyncSnapshotLocked(),
		Update:      c.updateSnapshotLocked(),
	}
	result.Settings.SOCKS5Password = ""
	result.ActiveSettings.SOCKS5Password = ""
	result.Queue.Desired = c.queueDesired
	routes := c.downloadRoutes
	monitor, monitorManual := c.monitor, c.monitorManual
	service, vrcxDismissed := c.service, c.vrcxImportDismissed
	result.ActionErrors = make(map[string]string, len(c.actionErrors))
	for source, message := range c.actionErrors {
		result.ActionErrors[source] = message
	}
	// Port ownership and running must come from the same snapshot. Binding,
	// releasing and probing ports share mu; engine I/O never holds it.
	if !running {
		videoAddress, httpsAddress := c.gatewayAddresses(hosts)
		result.PortOK = c.videoListener != nil || portAvailable(videoAddress) == nil
		if !result.PortOK {
			result.PortOwner = desktop.PortOwner(videoAddress)
		}
		result.HTTPSPortOK = c.https != nil || portAvailable(httpsAddress) == nil
		if !result.HTTPSPortOK {
			result.HTTPSPortOwner = desktop.PortOwner(httpsAddress)
		}
	}
	c.mu.Unlock()
	// A plain /api/status retains the full response for existing clients.
	if view := r.URL.Query().Get("view"); view != "summary" {
		result.UpstreamMonitor = &networkStatus{Status: monitorSnapshot(monitor, monitorManual)}
		if view == "network" {
			result.UpstreamMonitor.groupSources()
		}
		result.DownloadRoutes = routes.Snapshot()
	}
	if c.fileLogStatus != nil {
		result.FileLogError = c.fileLogStatus()
	}
	if c.workOpenError != nil {
		result.WorkError = applog.SafeError(c.workOpenError).Error()
	}
	result.VideoImportSuggested = result.VideoImportSuggested && result.Hosts.Ready && !result.Hosts.Managed && !result.Hosts.Conflict
	if c.storageOpenError != nil {
		result.StorageError = applog.SafeError(c.storageOpenError).Error()
	}
	if c.storageConfirmation != nil {
		result.StorageConfirmation = applog.SafeError(c.storageConfirmation).Error()
	}
	if store, err := c.businessStore(); err != nil {
		var confirmation *storageConfirmationRequired
		if errors.As(err, &confirmation) {
			result.StorageConfirmation = applog.SafeError(err).Error()
		} else {
			result.StorageError = applog.SafeError(err).Error()
		}
	} else if !vrcxDismissed {
		count, err := store.SongUsageCount(r.Context())
		result.VRCXImportAvailable = err == nil && count == 0
	}
	if service != nil {
		if err := service.StorageError(); err != nil {
			result.StorageError = applog.SafeError(err).Error()
		}
		result.Queue.Titles = service.QueueTitles()
		for i := range result.Queue.Failures {
			f := &result.Queue.Failures[i]
			f.Name = result.Queue.Titles[strconv.FormatInt(f.ID, 10)]
		}
	}
	result.StorageIssues = c.storageSettingsIssues(result.ActiveSettings, service)
	writeJSON(w, result)
}
