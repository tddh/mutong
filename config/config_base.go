package config

import (
	"time"

	"github.com/allegro/bigcache/v3"
	"github.com/twmb/franz-go/pkg/kgo"
	nebula "github.com/vesoft-inc/nebula-go/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"

	alert_model "gitee.com/tddh/mutong/models/alert"
	alert_service "gitee.com/tddh/mutong/services/alert"
)

type Config struct {
	Kubernetes       KubeConfig        `yaml:"kubernetes" json:"kubernetes"`
	Postgres         PostgresConfig    `yaml:"postgres" json:"postgres"`
	Kafka            Kafka             `yaml:"kafka" json:"kafka"`
	Nebula           Nebula            `yaml:"nebula" json:"nebula"`
	NebulaCleanup    NebulaCleanupConf `yaml:"nebulaCleanup" json:"nebulaCleanup"`
	Cache            Cache             `yaml:"cache" json:"cache"`
	Log              Log               `yaml:"log" json:"log"`
	Alert            Alert             `yaml:"alert" json:"alert"`
	Inspection       Inspection        `yaml:"inspection" json:"inspection"`
	Diagnosis        Diagnosis         `yaml:"diagnosis" json:"diagnosis"`
	Cluster          *Cluster
	BigCache         *bigcache.BigCache
	DB               *gorm.DB
	Logger           *zap.Logger
	ExcludeLabels    []string                   `yaml:"excludeLabels" json:"excludeLabels,omitempty"`
	Prometheus       PrometheusConf             `yaml:"prometheus" json:"prometheus"`
	Elasticsearch    ElasticsearchConf          `yaml:"elasticsearch" json:"elasticsearch"`
	Executor         ExecutorConf               `yaml:"executor" json:"executor"`
	ResourceProfiles map[string]ResourceProfile `yaml:"resourceProfiles" json:"resourceProfiles,omitempty"`
	// ResourceProfileFiles 显式指定的画像文件路径列表（留空则自动扫描 configs/profiles/*.yml）
	ResourceProfileFiles []string `yaml:"resourceProfileFiles" json:"resourceProfileFiles,omitempty"`
	// RoleConfig provides role-based access control (RBAC) configuration
	Role RoleConf `yaml:"roles" json:"roles"`
	// BusinessTopology provides business topology configuration
	BusinessTopology BusinessTopologyConf `yaml:"businessTopology" json:"businessTopology"`
	// Retrospective provides postmortem/retrospective configuration
	Retrospective RetrospectiveConf `yaml:"retrospective" json:"retrospective"`
	// Server holds HTTP server tuning parameters（导出硬编码为可配置项）
	Server ServerConfig `yaml:"server" json:"server"`
	// AlertSources holds external alert source configurations for cross-system alert integration
	AlertSources AlertSourceConfig `yaml:"alertSources" json:"alertSources"`
	// Auth holds authentication and authorization configuration
	Auth AuthConfig `yaml:"auth" json:"auth"`
	// OpenTelemetry holds distributed tracing configuration
	OpenTelemetry OpenTelemetryConf `yaml:"opentelemetry" json:"opentelemetry"`
	// ExternalSearch holds external knowledge base search configuration
	ExternalSearch ExternalSearchConfig `yaml:"external_search" json:"external_search"`
	// Sanitizer holds PII redaction and security rules configuration (applies to all external calls)
	Sanitizer SanitizerConfig `yaml:"sanitizer" json:"sanitizer"`
	// Terminal holds web terminal access control configuration
	Terminal TerminalConf `yaml:"terminal" json:"terminal"`
}

type ResourceProfile struct {
	Metrics []MetricProfile `yaml:"metrics" json:"metrics,omitempty"`
}

type MetricProfile struct {
	Name   string `yaml:"name" json:"name"`
	PromQL string `yaml:"promql" json:"promql"`
	Unit   string `yaml:"unit" json:"unit,omitempty"`
}

// ResourceProfileFile 表示单个资源类型的画像配置文件格式
// 用于 configs/profiles/ 目录下的独立 profile YAML 文件。
// topology/evidence 段已删除（X1：全仓库无消费方）；外部文件若仍含这两段，yaml 解析忽略未知字段。
type ResourceProfileFile struct {
	Kind    string          `yaml:"kind" json:"kind"`
	Metrics []MetricProfile `yaml:"metrics" json:"metrics,omitempty"`
}

// OpenTelemetryConf holds the configuration for OpenTelemetry tracing integration
// It is used by the trace querying services to connect to the collector (Jaeger/Tempo/OTLP).
type OpenTelemetryConf struct {
	Enabled      bool   `yaml:"enabled" json:"enabled"`
	CollectorURL string `yaml:"collectorURL" json:"collectorURL"`
	ServiceName  string `yaml:"serviceName" json:"serviceName"`
	Timeout      int    `yaml:"timeout" json:"timeout"`
}

type ExcludeLabels struct {
	ExcludeLabels map[string]string `yaml:"excludeLabels,inline" json:"excludeLabels,omitempty"`
}

type Cache struct {
	LifeTime         int  `yaml:"lifeTime" json:"lifeTime,omitempty"`                 // BigCache 条目存活时间（分钟），默认 40
	CleanWindow      int  `yaml:"cleanWindow" json:"cleanWindow,omitempty"`           // BigCache 清理窗口（分钟），默认 10
	Enable           bool `yaml:"enable" json:"enable,omitempty"`                     // 是否启用 ResourceCache
	HardMaxCacheSize int  `yaml:"hardMaxCacheSize" json:"hardMaxCacheSize,omitempty"` // 最大缓存大小（MB）
	Shards           int  `yaml:"shards" json:"shards,omitempty"`                     // BigCache 分片数
	ResyncInterval   int  `yaml:"resyncInterval" json:"resyncInterval,omitempty"`     // Informer resync 间隔（分钟），默认 30
}

type PostgresConfig struct {
	Host     string `yaml:"host" json:"host,omitempty"`
	Port     string `yaml:"port" json:"port,omitempty"`
	User     string `yaml:"user" json:"user,omitempty"`
	Pass     string `yaml:"pass" json:"pass,omitempty"`
	Database string `yaml:"database" json:"database,omitempty"`
	Pool     int    `yaml:"pool" json:"pool,omitempty"`
}

type Kafka struct {
	Broker              string `yaml:"broker" json:"broker"`
	Topic               string `yaml:"topic" json:"topic"`
	Group               string `yaml:"group" json:"group"`
	DeadLetterTopic     string `yaml:"deadLetterTopic" json:"deadLetterTopic,omitempty"`
	MaxRetries          int    `yaml:"maxRetries" json:"maxRetries,omitempty"`
	RetryBackoffMs      int    `yaml:"retryBackoffMs" json:"retryBackoffMs,omitempty"`
	MaxRecordBytes      int32  `yaml:"maxRecordBytes" json:"maxRecordBytes,omitempty"`
	MaxBrokerWriteBytes int32  `yaml:"maxBrokerWriteBytes" json:"maxBrokerWriteBytes,omitempty"`
	FetchMaxBytes       int32  `yaml:"fetchMaxBytes" json:"fetchMaxBytes,omitempty"`
	FetchMaxPartBytes   int32  `yaml:"fetchMaxPartBytes" json:"fetchMaxPartBytes,omitempty"`
	Client              *kgo.Client
	// Trace 专用 Kafka 配置（用于消费 OTel Collector 导出的 Traces）
	TraceTopic  string `yaml:"traceTopic" json:"traceTopic,omitempty"`
	TraceGroup  string `yaml:"traceGroup" json:"traceGroup,omitempty"`
	TraceClient *kgo.Client

	// Business Workload 专用 Kafka 配置（用于 BusinessLabelSyncer 消费 Workload 变更）
	BusinessWorkloadTopic  string `yaml:"businessWorkloadTopic" json:"businessWorkloadTopic,omitempty"`
	BusinessWorkloadGroup  string `yaml:"businessWorkloadGroup" json:"businessWorkloadGroup,omitempty"`
	BusinessWorkloadClient *kgo.Client

	// Flow 专用 Kafka 配置（用于消费 Beyla L4 network flow metrics）
	FlowTopic  string `yaml:"flowTopic" json:"flowTopic,omitempty"`
	FlowGroup  string `yaml:"flowGroup" json:"flowGroup,omitempty"`
	FlowClient *kgo.Client

	WorkloadKinds        []string `yaml:"workloadKinds" json:"workloadKinds,omitempty"`
	WorkerPoolSize       int      `yaml:"workerPoolSize" json:"workerPoolSize,omitempty"`
	TaskChanBuffer       int      `yaml:"taskChanBuffer" json:"taskChanBuffer,omitempty"`
	MaxBackoffMs         int      `yaml:"maxBackoffMs" json:"maxBackoffMs,omitempty"`
	PublishTimeoutSec    int      `yaml:"publishTimeoutSec" json:"publishTimeoutSec,omitempty"`
	KafkaSemaphore       int      `yaml:"kafkaSemaphore" json:"kafkaSemaphore,omitempty"`
	BizPublishChanBuffer int      `yaml:"bizPublishChanBuffer" json:"bizPublishChanBuffer,omitempty"`
}

type Nebula struct {
	Host  string `yaml:"host" json:"host"`
	Port  int    `yaml:"port" json:"port"`
	User  string `yaml:"user" json:"user"`
	Pass  string `yaml:"pass" json:"pass"`
	Space string `yaml:"space" json:"space"`
	// Pool        map[string]string `yaml:"pool" json:"pool"`
	SessionPool *nebula.SessionPool
}

// NebulaCleanupConf holds configuration for periodic cleanup of deleted K8s resources
type NebulaCleanupConf struct {
	Enabled         bool `yaml:"enabled" json:"enabled"`                 // 是否启用定时清理
	RetentionDays   int  `yaml:"retentionDays" json:"retentionDays"`     // 已删除资源保留天数
	CleanupInterval int  `yaml:"cleanupInterval" json:"cleanupInterval"` // 清理执行间隔（小时）
	BatchSize       int  `yaml:"batchSize" json:"batchSize"`             // 每批删除数量
}

type Log struct {
	Level   string `yaml:"level" json:"level,omitempty"`
	Path    string `yaml:"path" json:"path,omitempty"`
	MaxSize int    `yaml:"max_size" json:"maxSize,omitempty"`
	MaxAge  int    `yaml:"max_age" json:"maxAge,omitempty"`
	// Format 表示日志输出格式: json 或 console
	Format string `yaml:"format" json:"format,omitempty"`
	// Output 指定输出目标: stdout, file, 或 both
	Output string `yaml:"output" json:"output,omitempty"`
}

// Alert 告警配置
type Alert struct {
	Routing           AlertRouting                  `yaml:"routing" json:"routing"`
	Notifier          AlertNotifier                 `yaml:"notifier" json:"notifier"`
	Suppressor        AlertSuppressor               `yaml:"suppressor" json:"suppressor"`
	Cleanup           AlertCleanup                  `yaml:"cleanup" json:"cleanup"`
	Storage           AlertStorage                  `yaml:"storage" json:"storage"`
	StatsSyncInterval int                           `yaml:"statsSyncInterval" json:"statsSyncInterval"`
	Reconcile         alert_service.ReconcileConfig `yaml:"reconcile" json:"reconcile"`
}

// AlertStorage 告警存储配置
type AlertStorage struct {
	Type string `yaml:"type" json:"type"` // memory, mysql
}

// AlertRouting 告警路由配置
type AlertRouting struct {
	DefaultReceiver        string             `yaml:"defaultReceiver" json:"defaultReceiver"`
	DefaultChannel         string             `yaml:"defaultChannel" json:"defaultChannel"`
	DefaultSeverity        string             `yaml:"defaultSeverity" json:"defaultSeverity"`
	SeverityMapping        map[string]int     `yaml:"severityMapping" json:"severityMapping"`
	TeamRouting            map[string]string  `yaml:"teamRouting" json:"teamRouting"`
	BusinessContextRouting map[string]string  `yaml:"businessContextRouting" json:"businessContextRouting"`
	ServiceRouting         map[string]string  `yaml:"serviceRouting" json:"serviceRouting"`
	SeverityChannelRules   map[string]string  `yaml:"severityChannelRules" json:"severityChannelRules"`
	Inhibition             AlertInhibition    `yaml:"inhibition" json:"inhibition"`
	ImpactRouting          AlertImpactRouting `yaml:"impactRouting" json:"impactRouting"`
	Aggregation            AlertAggregation   `yaml:"aggregation" json:"aggregation"`
}

// AlertInhibition 声明式抑制规则配置
type AlertInhibition struct {
	Rules      []AlertInhibitionRule     `yaml:"rules" json:"rules"`
	Exceptions AlertInhibitionExceptions `yaml:"exceptions" json:"exceptions"`
}

// AlertInhibitionExceptions 抑制豁免（与 suppressor.severityExceptions 合并生效）
type AlertInhibitionExceptions struct {
	Severity    []string `yaml:"severity" json:"severity"`
	Criticality []string `yaml:"criticality" json:"criticality"`
}

// AlertInhibitionRule 单条声明式抑制规则：source 条件全部满足 + target 条件全部满足
// + topologyScope 内存在 source 告警 → 抑制 target 告警
type AlertInhibitionRule struct {
	Name          string                `yaml:"name" json:"name"`
	Source        AlertInhibitionSource `yaml:"source" json:"source"`
	Target        AlertInhibitionTarget `yaml:"target" json:"target"`
	TopologyScope string                `yaml:"topologyScope" json:"topologyScope"`
	TimeWindow    int                   `yaml:"timeWindow" json:"timeWindow"`
}

// AlertInhibitionSource 抑制源（根因告警）匹配条件
type AlertInhibitionSource struct {
	ResourceType string   `yaml:"resourceType" json:"resourceType"`
	ServiceType  string   `yaml:"serviceType" json:"serviceType"`
	Severity     []string `yaml:"severity" json:"severity"`
}

// AlertInhibitionTarget 被抑制方（衍生告警）匹配条件，alertLabels 值支持 ${source.xxx} 变量
type AlertInhibitionTarget struct {
	ResourceType string            `yaml:"resourceType" json:"resourceType"`
	AlertLabels  map[string]string `yaml:"alertLabels" json:"alertLabels"`
}

// AlertImpactRouting Stakeholder 影响通知配置
type AlertImpactRouting struct {
	Enabled                      bool              `yaml:"enabled" json:"enabled"`
	MinOwnerSeverity             string            `yaml:"minOwnerSeverity" json:"minOwnerSeverity"`
	DefaultStakeholderChannel    string            `yaml:"defaultStakeholderChannel" json:"defaultStakeholderChannel"`
	StakeholderDefaultReceiver   string            `yaml:"stakeholderDefaultReceiver" json:"stakeholderDefaultReceiver"`
	StakeholderRepeatInterval    int               `yaml:"stakeholderRepeatInterval" json:"stakeholderRepeatInterval"`
	StakeholderSeverityDowngrade map[string]string `yaml:"stakeholderSeverityDowngrade" json:"stakeholderSeverityDowngrade"`
	MaxStakeholderHops           *int              `yaml:"maxStakeholderHops" json:"maxStakeholderHops"`
	ExcludeTeamSelf              bool              `yaml:"excludeTeamSelf" json:"excludeTeamSelf"`
}

// AlertAggregation 告警分组配置（groupWait/groupInterval 支持 Go duration 字符串）
type AlertAggregation struct {
	Enabled       bool     `yaml:"enabled" json:"enabled"`
	GroupBy       []string `yaml:"groupBy" json:"groupBy"`
	GroupWait     string   `yaml:"groupWait" json:"groupWait"`
	GroupInterval string   `yaml:"groupInterval" json:"groupInterval"`
}

// AlertNotifier 告警通知配置
type AlertNotifier struct {
	SlackWebhookURL string            `yaml:"slackWebhookUrl" json:"slackWebhookUrl"`
	PagerDutyAPIKey string            `yaml:"pagerdutyApiKey" json:"pagerdutyApiKey"`
	DingTalkWebhook string            `yaml:"dingtalkWebhook" json:"dingtalkWebhook"`
	EmailConfig     *AlertEmailConfig `yaml:"emailConfig" json:"emailConfig"`
	ChannelEnabled  map[string]bool   `yaml:"channelEnabled" json:"channelEnabled"`
}

// AlertEmailConfig 邮件通知配置
type AlertEmailConfig struct {
	SMTPHost     string `yaml:"smtpHost" json:"smtpHost"`
	SMTPPort     int    `yaml:"smtpPort" json:"smtpPort"`
	SMTPUser     string `yaml:"smtpUser" json:"smtpUser"`
	SMTPPassword string `yaml:"smtpPassword" json:"smtpPassword"`
	FromAddress  string `yaml:"fromAddress" json:"fromAddress"`
}

// AlertSuppressor 告警抑制配置
type AlertSuppressor struct {
	RuleChains            []string `yaml:"ruleChains" json:"ruleChains"`
	TimeWindowSeconds     int      `yaml:"timeWindowSeconds" json:"timeWindowSeconds"`
	MaxDepth              int      `yaml:"maxDepth" json:"maxDepth"`
	SeverityExceptions    []string `yaml:"severityExceptions" json:"severityExceptions"`
	CriticalityExceptions []string `yaml:"criticalityExceptions" json:"criticalityExceptions"`
	MaxAlertAgeMinutes    int      `yaml:"maxAlertAgeMinutes" json:"maxAlertAgeMinutes"`
	CleanupIntervalSec    int      `yaml:"cleanupIntervalSec" json:"cleanupIntervalSec"`
}

// AlertCleanup 告警清理配置
type AlertCleanup struct {
	CleanupInterval   int `yaml:"cleanupInterval"`   // 清理间隔 (小时)
	RetentionDuration int `yaml:"retentionDuration"` // 保留时长 (小时)
}

type AlertSourceConfig struct {
	Sources []alert_model.AlertSource `yaml:"sources" json:"sources"`
}

type KubeConfig struct {
	Config   string         `yaml:"config" json:"config,omitempty"`
	Clusters []ClusterEntry `yaml:"clusters" json:"clusters,omitempty"`
	// AllowSecretReveal 允许 admin 经 live 端点读取 Secret 明文（默认 false；关闭时 reveal 请求 403）。
	AllowSecretReveal bool `yaml:"allowSecretReveal" json:"allowSecretReveal"`
}

type ClusterEntry struct {
	Name    string `yaml:"name" json:"name"`
	Config  string `yaml:"config" json:"config"`
	Context string `yaml:"context" json:"context"`
	Region  string `yaml:"region" json:"region"`
	Enable  bool   `yaml:"enable" json:"enable"`
}

// Inspection 巡检配置
type Inspection struct {
	Enabled   bool     `yaml:"enabled"`
	CronSpec  string   `yaml:"cronSpec"`
	RuleFiles []string `yaml:"ruleFiles"` // 巡检规则文件路径，为空则使用 configs/rules/inspection/
	PluginDir string   `yaml:"pluginDir"` // command 插件白名单目录，为空则使用 /etc/mutong/plugins
}

type Diagnosis struct {
	Enabled             bool         `yaml:"enabled" json:"enabled"`
	ConfidenceThreshold float64      `yaml:"confidenceThreshold" json:"confidenceThreshold"`
	CacheTTL            int          `yaml:"cacheTTL" json:"cacheTTL"`
	ResultRetentionDays int          `yaml:"resultRetentionDays" json:"resultRetentionDays"`
	StatsSyncInterval   int          `yaml:"statsSyncInterval" json:"statsSyncInterval"`
	LLM                 DiagnosisLLM `yaml:"llm" json:"llm"`
	Session             SessionConf  `yaml:"session" json:"session"`
}

type SessionConf struct {
	Enabled  bool   `yaml:"enabled" json:"enabled"`
	Redis    string `yaml:"redis" json:"redis"`
	Password string `yaml:"password" json:"password"`
	DB       int    `yaml:"db" json:"db"`
	TTL      int    `yaml:"ttl" json:"ttl"`
}

type DiagnosisLLM struct {
	Provider      string          `yaml:"provider" json:"provider"`
	Model         string          `yaml:"model" json:"model"`
	APIKey        string          `yaml:"apiKey" json:"apiKey"`
	BaseURL       string          `yaml:"baseURL" json:"baseURL"`
	Endpoint      string          `yaml:"endpoint" json:"endpoint"`
	Timeout       int             `yaml:"timeout" json:"timeout"`
	MaxTokens     int             `yaml:"maxTokens" json:"maxTokens"`
	ContextWindow int             `yaml:"contextWindow" json:"contextWindow"`
	Embedding     EmbeddingConfig `yaml:"embedding" json:"embedding"`
	Rerank        RerankConfig    `yaml:"rerank" json:"rerank"`
}

type EmbeddingConfig struct {
	Model   string `yaml:"model" json:"model"`
	APIKey  string `yaml:"apiKey" json:"apiKey"`
	BaseURL string `yaml:"baseURL" json:"baseURL"`
}

// RerankConfig 检索精排（OpenAI 兼容 /rerank，如 dashscope qwen3-rerank）。
// 未启用或调用失败时检索链自动退化为原有融合排序，不阻断诊断。
type RerankConfig struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Model   string `yaml:"model" json:"model"`
	APIKey  string `yaml:"apiKey" json:"apiKey"`
	BaseURL string `yaml:"baseURL" json:"baseURL"`
	TopN    int    `yaml:"topN" json:"topN"`
}

type PrometheusConf struct {
	Enabled bool                `yaml:"enabled" json:"enabled"`
	URL     string              `yaml:"url" json:"url"`
	Timeout int                 `yaml:"timeout" json:"timeout"`
	Cache   PrometheusCacheConf `yaml:"cache" json:"cache"`
}

// PrometheusCacheConf defines cache settings for Prometheus query results
// that are safe to cache (e.g. range queries). Cache is optional and is
// controlled by PrometheusConf.Cache.Enabled.
type PrometheusCacheConf struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	TTL     int  `yaml:"ttl" json:"ttl"`         // seconds
	MaxSize int  `yaml:"maxSize" json:"maxSize"` // maximum number of entries (approximate)
}

type ElasticsearchConf struct {
	Addresses      []string          `yaml:"addresses" json:"addresses"`
	IndexPattern   string            `yaml:"indexPattern" json:"indexPattern"`
	ServiceToIndex map[string]string `yaml:"serviceToIndex" json:"serviceToIndex,omitempty"`
	Username       string            `yaml:"username" json:"username"`
	Password       string            `yaml:"password" json:"password"`
	Timeout        int               `yaml:"timeout" json:"timeout"`
}

// ExecutorConf contains configuration for the self-healing executor
type ExecutorConf struct {
	Enabled              bool                  `yaml:"enabled" json:"enabled"`
	AutoMode             bool                  `yaml:"autoMode" json:"autoMode"`
	AuditLog             AuditLogConf          `yaml:"auditLog" json:"auditLog"`
	Actions              map[string]ActionConf `yaml:"actions" json:"actions"`
	DefaultNamespace     string                `yaml:"defaultNamespace" json:"defaultNamespace,omitempty"`
	MaxRestartCount      int                   `yaml:"maxRestartCount" json:"maxRestartCount,omitempty"`
	CoolDownMinutes      int                   `yaml:"coolDownMinutes" json:"coolDownMinutes,omitempty"`
	GracePeriodSec       int                   `yaml:"gracePeriodSec" json:"gracePeriodSec,omitempty"`
	DeleteGracePeriodSec int                   `yaml:"deleteGracePeriodSec" json:"deleteGracePeriodSec,omitempty"`
	MaxReplicas          int                   `yaml:"maxReplicas" json:"maxReplicas,omitempty"`
	DefaultHPA           DefaultHPAConfig      `yaml:"defaultHPA" json:"defaultHPA,omitempty"`
}

type DefaultHPAConfig struct {
	MinReplicas int32 `yaml:"minReplicas" json:"minReplicas"`
	MaxReplicas int32 `yaml:"maxReplicas" json:"maxReplicas"`
	TargetCPU   int32 `yaml:"targetCPU" json:"targetCPU"`
}

// AuditLogConf defines how audit logs are stored/persisted for executor
// This supports both in-memory storage and MySQL-based persistence.
// Backward compatibility is preserved via the existing ConnectionString/Table
// fields, while a new nested MySQL config can be supplied for explicit MySQL
// based persistence.
type AuditLogConf struct {
	Type             string            `yaml:"type" json:"type"`
	ConnectionString string            `yaml:"connectionString" json:"connectionString"`
	Table            string            `yaml:"table" json:"table"`
	MySQL            AuditLogMySQLConf `yaml:"mysql" json:"mysql"`
	// OperationTable 操作审计表名（留空使用 DefaultOperationAuditTable）
	OperationTable string `yaml:"operationTable" json:"operationTable,omitempty"`
}

// AuditLogMySQLConf holds MySQL specific configuration for audit log storage
// when Type is set to "mysql".
type AuditLogMySQLConf struct {
	Host     string `yaml:"host" json:"host"`
	Port     string `yaml:"port" json:"port"`
	User     string `yaml:"user" json:"user"`
	Password string `yaml:"password" json:"password"`
	Database string `yaml:"database" json:"database"`
	Pool     int    `yaml:"pool" json:"pool"`
	Table    string `yaml:"table" json:"table"`
}

// ActionConf defines per-action auto-approval thresholds and risk
type ActionConf struct {
	Risk          string  `yaml:"risk" json:"risk"`
	AutoThreshold float64 `yaml:"autoThreshold" json:"autoThreshold"`
}

type ResourceMap struct {
	Name     string
	Resource string
	Labels   map[string]string
	Yaml     interface{}
	Type     string
}

// RoleConf holds RBAC configuration loaded from config.yaml
type RoleConf struct {
	Enabled     bool             `yaml:"enabled" json:"enabled"`
	DefaultRole string           `yaml:"defaultRole" json:"defaultRole"`
	Roles       []RoleDefinition `yaml:"roles" json:"roles"`
}

// RoleDefinition describes a single role and its permissions and dashboard
type RoleDefinition struct {
	Name        string   `yaml:"name" json:"name"`
	Permissions []string `yaml:"permissions" json:"permissions"`
	Dashboard   string   `yaml:"dashboard" json:"dashboard"`
}

// Cluster 集群信息
type Cluster struct {
	gorm.Model       `json:"-"`
	Region           string                       `gorm:"column:region;index:idx_cluster,unique;size:20;; not null"`
	Name             string                       `gorm:"column:name;index:idx_cluster,unique;size:64; not null"`
	Config           string                       `gorm:"column:config;type:text; not null"`
	Context          string                       `gorm:"column:context; not null"`
	Endpoint         string                       `gorm:"column:endpoint;size:256"`
	Status           string                       `gorm:"column:status;size:20;default:unknown"`
	LastHealthCheck  time.Time                    `gorm:"column:last_health_check"`
	K8sClusterClient map[string]*K8sClusterClient `gorm:"-"`
	Enable           bool                         `gorm:"column:enable;index; not null"`
}

type K8sClusterClient struct {
	Name                string
	RootRawConfig       *api.Config
	RootRestConfig      *rest.Config
	RootKubeClientSet   *kubernetes.Clientset
	RootDiscoveryClient *discovery.DiscoveryClient
	RootClientConfig    *clientcmd.OverridingClientConfig
	Factory             *informers.SharedInformerFactory
	Status              string
	LastHealthCheck     time.Time
}

func (c Cluster) TableName() string {
	return "cluster"
}

// GetExecutorConf returns the executor configuration
func (c *Config) GetExecutorConf() ExecutorConf {
	return c.Executor
}

// BusinessTopologyConf holds business topology configuration
type BusinessTopologyConf struct {
	Enabled              bool                             `yaml:"enabled" json:"enabled"`
	NamespaceMapping     map[string]NamespaceMappingEntry `yaml:"namespaceMapping" json:"namespaceMapping"`
	AppNameNormalization AppNameNormalizationConf         `yaml:"appNameNormalization" json:"appNameNormalization"`
	KnownServices        map[string]KnownServiceEntry     `yaml:"knownServices" json:"knownServices"`
}

// KnownServiceEntry 定义静态配置的 IP 到服务映射
type KnownServiceEntry struct {
	Name      string `yaml:"name" json:"name"`
	Namespace string `yaml:"namespace" json:"namespace"`
}

// AppNameNormalizationConf defines automatic app name normalization rules.
// When no business label is found, these rules are applied to derive a
// normalized app name from the K8s resource name before falling back to
// the raw resource name.
type AppNameNormalizationConf struct {
	Enabled bool                     `yaml:"enabled" json:"enabled"`
	Rules   []NormalizationRuleEntry `yaml:"rules" json:"rules"`
}

// NormalizationRuleEntry defines a single normalization rule.
// Each rule can be scoped to specific namespaces and workload kinds.
type NormalizationRuleEntry struct {
	Name           string   `yaml:"name" json:"name"`               // Human-readable rule description
	NamespaceMatch string   `yaml:"namespaceMatch,omitempty"`       // Glob pattern for namespace (empty = all)
	KindMatch      []string `yaml:"kindMatch,omitempty"`            // Workload kinds to match (empty = all)
	Pattern        string   `yaml:"pattern" json:"pattern"`         // Regex pattern to match
	Replacement    string   `yaml:"replacement" json:"replacement"` // Replacement template ($1, $2, ...)
}

// NamespaceMappingEntry defines how a namespace maps to business attributes
type NamespaceMappingEntry struct {
	BusinessUnit string `yaml:"businessUnit" json:"businessUnit"`
	Team         string `yaml:"team" json:"team"`
	Criticality  string `yaml:"criticality" json:"criticality"`
	Environment  string `yaml:"environment" json:"environment"`
}

// RetrospectiveConf holds postmortem/retrospective configuration
type RetrospectiveConf struct {
	RetentionDays int                   `yaml:"retentionDays" json:"retentionDays"`
	AutoTrigger   AutoRetrospectiveConf `yaml:"autoTrigger" json:"autoTrigger"`
}

// AutoRetrospectiveConf holds auto-trigger configuration for retrospective generation
type AutoRetrospectiveConf struct {
	Enabled                  bool   `yaml:"enabled" json:"enabled"`
	DelayMinutes             int    `yaml:"delayMinutes" json:"delayMinutes"`
	MinSeverity              string `yaml:"minSeverity" json:"minSeverity"`
	MaxPerHour               int    `yaml:"maxPerHour" json:"maxPerHour"`
	SkipIfDiagnosisOlderThan string `yaml:"skipIfDiagnosisOlderThan" json:"skipIfDiagnosisOlderThan"`
}

// ZitadelConfig holds Zitadel OIDC configuration.
type ZitadelConfig struct {
	Issuer       string   `yaml:"issuer" json:"issuer"`
	ClientID     string   `yaml:"client_id" json:"client_id"`
	ClientSecret string   `yaml:"client_secret" json:"client_secret"`
	RedirectURI  string   `yaml:"redirect_uri" json:"redirect_uri"`
	Scopes       []string `yaml:"scopes" json:"scopes"`
	Audience     string   `yaml:"audience" json:"audience"`
	DeviceClient string   `yaml:"device_client" json:"device_client"`
}

// AuthConfig holds authentication and authorization configuration.
type AuthConfig struct {
	Mode         string `yaml:"mode" json:"mode"`
	GlobalSecret string `yaml:"global_secret" json:"global_secret"`
	// RBACMode controls policy enforcement: enforce (default), shadow, or off.
	RBACMode string        `yaml:"rbac_mode" json:"rbac_mode"`
	Zitadel  ZitadelConfig `yaml:"zitadel" json:"zitadel"`
}

// ServerConfig holds HTTP server tuning parameters.
// yaml tags are required: loadConfigDir merges config.*.yaml with yaml.v3,
// which lowercases untagged field names and would silently drop every key here.
type ServerConfig struct {
	Address            string `mapstructure:"address" yaml:"address"`
	Port               int    `mapstructure:"port" yaml:"port"`
	ReadTimeoutSec     int    `mapstructure:"readTimeoutSec" yaml:"readTimeoutSec"`
	WriteTimeoutSec    int    `mapstructure:"writeTimeoutSec" yaml:"writeTimeoutSec"`
	IdleTimeoutSec     int    `mapstructure:"idleTimeoutSec" yaml:"idleTimeoutSec"`
	ShutdownTimeoutSec int    `mapstructure:"shutdownTimeoutSec" yaml:"shutdownTimeoutSec"`
	RateLimitPerSec    int    `mapstructure:"rateLimitPerSec" yaml:"rateLimitPerSec"`
	// EnableSwagger exposes /swagger/*any. Disabled by default.
	EnableSwagger bool `mapstructure:"enableSwagger" yaml:"enableSwagger"`
	// SSEWriteTimeoutSec is the write timeout for SSE streaming endpoints.
	// SSE connections (diagnosis chat/stream) need a much longer timeout than
	// regular HTTP requests because LLM inference can pause for tens of seconds
	// between chunks. Default: 300 (5 minutes).
	SSEWriteTimeoutSec int `mapstructure:"sseWriteTimeoutSec" yaml:"sseWriteTimeoutSec"`
	// GrafanaURL 是监控页看板入口的上游地址（如 http://10.225.14.28:30869）。
	// 配置后注册 /grafana/* 同源反代（mutong 登录把门）；留空则不注册。
	GrafanaURL string `mapstructure:"grafanaURL" yaml:"grafanaURL"`
	// GrafanaUser/GrafanaPassword 供服务端代拉看板列表（/api/v1/monitoring/grafana/dashboards）
	// Basic Auth 使用；建议 Grafana 只读 Viewer 账号。留空则该接口 503。
	GrafanaUser     string `mapstructure:"grafanaUser" yaml:"grafanaUser"`
	GrafanaPassword string `mapstructure:"grafanaPassword" yaml:"grafanaPassword"`
}
