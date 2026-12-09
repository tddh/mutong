package controllers

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"gitee.com/tddh/mutong/interfaces"
	alert_svc "gitee.com/tddh/mutong/services/alert"
	diagnosis_svc "gitee.com/tddh/mutong/services/diagnosis"
)

type StatusController struct {
	logger            *zap.Logger
	diagEngine        *diagnosis_svc.Engine
	alertService      *alert_svc.AlertService
	graphDB           interfaces.GraphDB
	deepDiagAvailable bool
	deepDiagChecked   bool
}

func NewStatusController(
	logger *zap.Logger,
	diagEngine *diagnosis_svc.Engine,
	alertService *alert_svc.AlertService,
	graphDB interfaces.GraphDB,
) *StatusController {
	return &StatusController{
		logger:       logger,
		diagEngine:   diagEngine,
		alertService: alertService,
		graphDB:      graphDB,
	}
}

// SetDeepDiagnosisStatus 显式暴露深度排查可用性（N8：provider 不支持工具调用时不再静默降级）。
func (c *StatusController) SetDeepDiagnosisStatus(available bool) {
	c.deepDiagAvailable = available
	c.deepDiagChecked = true
}

func (c *StatusController) RegisterRoutes(app *gin.Engine) {
	api := app.Group("/api/v1")
	api.GET("/diagnosis/status", c.GetDiagnosisStatus)
	api.GET("/alerts/suppression/status", c.GetSuppressionStatus)
	api.GET("/system/status", c.GetSystemStatus)
}

func (c *StatusController) GetDiagnosisStatus(ctx *gin.Context) {
	if c.diagEngine == nil {
		ctx.JSON(http.StatusOK, gin.H{
			"llm":       gin.H{"configured": false, "available": false},
			"diagnosis": gin.H{"totalDiagnoses": 0, "llmCalls": 0, "ruleOnlyCalls": 0},
		})
		return
	}
	payload := gin.H{
		"llm":       c.diagEngine.GetLLMStatus(),
		"diagnosis": c.diagEngine.GetDiagnosisStats(),
	}
	if c.deepDiagChecked {
		payload["deep_diagnosis"] = gin.H{"available": c.deepDiagAvailable}
	}
	ctx.JSON(http.StatusOK, payload)
}

func (c *StatusController) GetSuppressionStatus(ctx *gin.Context) {
	if c.alertService == nil {
		ctx.JSON(http.StatusOK, gin.H{"ruleEngine": gin.H{"enabled": false}})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{
		"ruleEngine": c.alertService.GetSuppressionStatus(),
	})
}

func (c *StatusController) GetSystemStatus(ctx *gin.Context) {
	result := gin.H{}

	if c.diagEngine != nil {
		result["diagnosis"] = gin.H{
			"llm":       c.diagEngine.GetLLMStatus(),
			"diagnosis": c.diagEngine.GetDiagnosisStats(),
		}
	} else {
		result["diagnosis"] = gin.H{
			"llm":       gin.H{"configured": false, "available": false},
			"diagnosis": gin.H{"totalDiagnoses": 0, "llmCalls": 0, "ruleOnlyCalls": 0},
		}
	}

	if c.alertService != nil {
		alertStatus := c.alertService.GetStatus()
		supStatus := c.alertService.GetSuppressionStatus()
		result["alerts"] = gin.H{
			"metrics":     alertStatus.Metrics,
			"suppression": supStatus,
		}
	} else {
		result["alerts"] = gin.H{
			"metrics":     gin.H{"receivedTotal": 0, "suppressedTotal": 0, "notifiedTotal": 0, "activeFiring": 0, "activeResolved": 0},
			"suppression": gin.H{"ruleEngineEnabled": false},
		}
	}

	if c.graphDB != nil {
		_, cancel := context.WithTimeout(ctx.Request.Context(), 3*time.Second)
		defer cancel()
		_, err := c.graphDB.Execute("SHOW SPACES;")
		result["infrastructure"] = gin.H{"nebula": gin.H{"available": err == nil}}
	} else {
		result["infrastructure"] = gin.H{"nebula": gin.H{"available": false}}
	}

	ctx.JSON(http.StatusOK, result)
}
