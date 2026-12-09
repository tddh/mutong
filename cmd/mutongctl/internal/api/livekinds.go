package api

// LiveKind 描述一个可经 live 端点读取的 Kind 及其 CLI 子命令名/别名。
// Kind 值与服务端 pkg/k8sgvr 的规范名一致；别名仅为 CLI 便利。
type LiveKind struct {
	Command       string
	Aliases       []string
	Kind          string
	ClusterScoped bool
}

// LiveKinds 覆盖平台已建模但此前 CLI 读不到的内置资源。
// 旧子命令（pods/nodes/deployments/...）保留不动。
var LiveKinds = []LiveKind{
	{Command: "configmaps", Aliases: []string{"configmap", "cm"}, Kind: "ConfigMap"},
	{Command: "secrets", Aliases: []string{"secret"}, Kind: "Secret"},
	{Command: "pvcs", Aliases: []string{"pvc", "persistentvolumeclaims"}, Kind: "PersistentVolumeClaim"},
	{Command: "pvs", Aliases: []string{"pv", "persistentvolumes"}, Kind: "PersistentVolume", ClusterScoped: true},
	{Command: "ingresses", Aliases: []string{"ingress", "ing"}, Kind: "Ingress"},
	{Command: "jobs", Aliases: []string{"job"}, Kind: "Job"},
	{Command: "cronjobs", Aliases: []string{"cronjob"}, Kind: "CronJob"},
	{Command: "serviceaccounts", Aliases: []string{"serviceaccount", "sa"}, Kind: "ServiceAccount"},
	{Command: "namespaces", Aliases: []string{"namespace", "ns"}, Kind: "Namespace", ClusterScoped: true},
	{Command: "replicasets", Aliases: []string{"replicaset", "rs"}, Kind: "ReplicaSet"},
}
