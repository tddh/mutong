package interfaces

import (
	"context"
)

type K8sResourceInterface interface {
	Get(RequestContext) (interface{}, error)
	Collect(string)
	CollectWithContext(context.Context, string)
	Relationship(string)
	GetAllResources(RequestContext) (interface{}, error)
	GetAllRelationships(RequestContext) (interface{}, error)
	GetKindsAndNamespaces(RequestContext) (interface{}, error)
	SearchResourceRelationship(RequestContext) (interface{}, error)
	GetResourceDefine(RequestContext) (interface{}, error)
	ListLiveResources(RequestContext) (interface{}, error)
	GetLiveResource(RequestContext, bool) (interface{}, error)
	SecretRevealAudit(userUUID, kind, ns, name, cluster, clientIP string, allowed bool, reason string)
	SuggestResources(RequestContext) (interface{}, error)
	ConsumeKafkaMessages()
	ConsumeKafkaMessagesWithContext(context.Context)
	Stop()
}
