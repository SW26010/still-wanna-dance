export type ThemePreference = 'system' | 'light' | 'dark';
export interface Settings {
  theme: ThemePreference;
  logLevel: 'off' | 'error' | 'warn' | 'info' | 'debug';
  logBudgetBytes: number;
	retainFavorites: boolean;
  databasePath: string; videoDir: string; blockCacheDir: string; videoBudgetBytes: number; videoStorageMode: 'none' | 'limited' | 'unlimited'; requestRetentionMode: 'none' | 'limited' | 'unlimited'; requestRetentionDays: number;
  prepareAheadSeconds: number; downloadConcurrencySoftLimit: number; downloadGrowIntervalMS: number; localProtectionGraceSeconds: number; upstreamMode: string;
  proxyBackend: string; socks5Address: string; socks5Username: string; socks5Password?: string;
  directPresetIPs?: string[];
  autoAccelerate: boolean; autoOpenWebUI: boolean; exitWithVRChat: boolean; restoreHostsOnStopOrExit: boolean; vrchatLogDir: string;
}
export interface Job {
	 target?: {songID?:string;resource?:string};
  running?: boolean; scanOnly?: boolean; phase?: string; error?: string; total?: number; checked?: number;
  hits?: number; downloaded?: number; missing?: number; unresolved?: number; reused?: number; failed?: number; skipped?: number; current?: string;
  updated?: string; budgetReached?: boolean; catalogWarning?: string; catalog?: {revision?:string};
}
export interface BatchJob extends Job { id?: string }
export interface BatchFailurePage { offset:number;total:number;failures:{id:number;name:string;error:string}[]|null }
export interface ImportJob extends Job {
  id?: number; imported?: number; skipped?: number; deleted?: number; cleanupAvailable?: boolean;
  present?: boolean; pausing?: boolean; paused?: boolean; scopeMismatch?: boolean; source?: string; videoDir?: string; detail?: string;
}
export interface HealthResult {
  operation: string; route: string; mode: string; entry: string; state: string; channelID?: string; ip?: string;
  reason?: string; localDiagnostic?: string; localObservedAt?: string; estimatedLatencyMS?: number; estimatedSpeedBPS?: number; probeDurationMS?: number;
  observedAt?: string; validUntil?: string; catalogTime?: string; sampleSongID?: number; http?: number;
  throughputSongID?: number; throughputObservedAt?: string; transferDurationMS?: number; transferredBytes?: number;
  sources?: {api: string; node: string; apiChannelID?: string}[];
}
export interface DownloadRoute {
  host: string; ip?: string; observedAt: string; source: 'sample'|'download'; failed?: boolean;
  blockDurationNs?: number; blockAt?: string;
}
export interface Health {
  closed?: boolean; checking?: boolean; manual?: boolean; checkKind?: string;
  sourcesByRoute?: Record<string, HealthResult['sources']>;
  results?: HealthResult[]; finished?: string; nextCheck?: string;
  policy?: { throughputInterval?: number };
}
export interface UpdateStatus {
  checking: boolean; result: 'unknown' | 'current' | 'available'; reason?: 'failed' | 'not_found' | 'version' | 'rate_limited';
  checkedAt?: string; latestVersion?: string; releaseURL?: string; repositoryURL?: string; startupNotice?: boolean;
}
export interface Status {
  downloadRoutes?: DownloadRoute[];
  vrcxImportAvailable: boolean;
  videoImportSuggested: boolean;
  proxyModeMigrated?: boolean;
  update?: UpdateStatus;
  running: boolean; settings: Settings; activeSettings: Settings; restartRequired: boolean;
  gameResolution?: {issue?: 'mismatch'|'mixed'|'unavailable'};
  missingGameRequest?: boolean;
  hosts: {ready: boolean; readFailed?: boolean; managed?: boolean; exitRestorePrepared?: boolean; authorizationID?: string; conflict?: boolean; message: string}; portOK: boolean; httpsPortOK: boolean;
  portOwner?: {name: string; pid: number}; httpsPortOwner?: {name: string; pid: number}; cdnError?: string;
  storageError?: string; storageConfirmation?: string; storageIssues?: Record<string,{message:string;severity:'error'|'warning';value:string}>; workError?: string; actionErrors?: Record<string,string>; batch: BatchJob; lastBatch: BatchJob; import: ImportJob;
  fileLogError?: string;
  queue: {running?: boolean; desired?: boolean; current?: number; active?: number[]; blocked?: number[]; songs?: {songId: number}[]; titles?: Record<string,string>; file?: string; completed?: number; logError?: string; failures?: {id: number}[] | null};
  socks5PasswordSet?: boolean; socks5CredentialError?: string;
  socks5Service?: {checking:boolean;closed:boolean;state:string;error?:string;authenticated:boolean;latencyMS:number|null;observedAt:string;nextCheck:string};
  proxyNodes?: {configuration?: {name?:string;nodes:number;groups:number;importedAt?:string};saved?: number; loaded?: number; dashboard?: boolean; dashboardError?: string; error?: string; activeError?: string};
  activation?: {phase?: string; error?: string; connectionError?: string; started?: string; readyAt?: string; firstRequest?: string};
  defaultLogDir: string; defaultDatabasePath: string; defaultVideoDir: string; defaultBlockCacheDir: string; portableDir: string; upstreamMonitor?: Health; catalogSync?: {initializing:boolean;checking:boolean;finished?:string;updated?:string;nextCheck?:string;error?:string};
}
export interface Inventory {
  updated?: string; coverageKnown?: boolean; totalSongs: number; coveredSongs: number; unresolvedSongs?: number; scanning?: boolean; error?: string;
  catalogRevision?: string; catalog?: {revision?: string; source?: string};
}
export interface Song { id: string; title?: string }
export type SongPolicy = 'normal' | 'blocked' | 'favorite';
export interface SongPage {storageID:string;videoError?:string;entries:{id:string;title:string;policy:SongPolicy;saved:boolean}[];total:number}
export interface CacheEntry {
  key: string; stamp: string; bytes: number; songs: Song[]; songCount: number; known: boolean; protected: boolean; state: string; lastRequest: number;
}
export interface LibrarySong {id:string;title:string;artist:string;dancer:string;group:string;policy:SongPolicy;score:number;hasDemand:boolean;resource:string}
export interface LibraryResource {key:string;size:number|null;duration:number|null;songs:Song[];songCount:number;local:CacheEntry|null}
export interface LibraryCoverChoice {source:'local'|'category';refresh?:boolean}
export interface LibraryPage {storageID:string;databaseID:string;videoError?:string;songs:LibrarySong[];resources:Record<string,LibraryResource>;keys:string[];total:number;fileCount:number;totalBytes:number;covers?:Record<string,LibraryCoverChoice>}
export interface ResponseSources {downloadBytes:number;cacheBytes:number;localBytes:number}
export interface RequestRecord {
	sources?:ResponseSources|null;
  songID?:string; songTitle?:string; completedAt?:number|null; responseBytes?:number|null; firstBodyNS?:number|null; firstBodyBlocking?:boolean|null;
  id: number; at: number; resource: string; method: string; range?: string; elapsedMS: number; bytes: number; status: number;
  outcome: string;
}
export interface Download {
  id: number; resource: string; songs?: Song[]; moreSongs?: boolean; host: string; stage: string; size: number; bytes: number; bytesPerSecond: number; idleMS: number;
}
export const dated = (value?: string) => !!value && !value.startsWith('0001');
export const date = (value?: string | number) => typeof value === 'number' || dated(value) ? new Date(value!).toLocaleString() : '—';
export const gib = (value = 0) => (value / 1073741824).toFixed(3) + ' GiB';
export const mb = (value = 0) => (value / 1e6).toFixed(3) + ' MB';
export const active = (s?: Status) => ['checking', 'starting', 'hosts', 'stopping'].includes(s?.activation?.phase || '');

// Describe the current runtime policy, never a saved but unapplied choice.
export function exitConnectionMessage(s?: Status): string {
  if (!s) return '退出按当前设置处理游戏连接。';
  if (!s.activeSettings.restoreHostsOnStopOrExit) return '退出时会保留已有的游戏接入设置。下次播放前，请启动 SWD 并确认加速已开启。';
  if (s.hosts.managed && !s.hosts.exitRestorePrepared) return '尚未取得恢复权限，可在游戏连接状态中点击「修复」；直接退出会保留接入。';
  return '退出时会恢复游戏直连。';
}

export interface RequestStatistics {from:number;to:number;oldestAt:number|null;limit:number;requests:number;sourceSamples:number;sources:ResponseSources;blocking:{samples:number;p50MS:number|null;p95MS:number|null};ready:{samples:number;p50MS:number|null;p95MS:number|null}}
