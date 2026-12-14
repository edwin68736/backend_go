package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"tukifac/pkg/billingstate"
	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// StatusWebhookPayload POST /api/internal/fiscal/status desde facturador_lycet.
type StatusWebhookPayload struct {
	TenantID          uint   `json:"tenant_id"`
	TenantSlug        string `json:"tenant_slug"`
	SaleID            uint   `json:"sale_id"`
	DocumentUUID      string `json:"document_uuid"`
	FiscalFingerprint string `json:"fiscal_fingerprint"`
	EventID           string `json:"event_id"`
	Status            string `json:"status"`
	Provider          string `json:"provider"`
	SendMode          string `json:"send_mode"`
	XMLURL            string `json:"xml_url"`
	XMLSignedURL      string `json:"xml_signed_url"`
	UnsignedXMLURL    string `json:"unsigned_xml_url"`
	CDRURL            string `json:"cdr_url"`
	PDFURL            string `json:"pdf_url"`
	Hash              string `json:"hash"`
	Ticket            string `json:"ticket"`
	SunatCode         string `json:"sunat_code"`
	SunatMessage      string `json:"sunat_message"`
	SunatCDRNotes     json.RawMessage `json:"sunat_cdr_notes"`
	RetryCount        int    `json:"retry_count"`
	// AcceptanceRevoked: una persona revocó en el facturador una aceptación falsa (p. ej. CDR de otro comprobante con el
	// mismo número). Es la ÚNICA señal que permite bajar de aceptado/observado a rechazado.
	AcceptanceRevoked bool   `json:"acceptance_revoked"`
	RevokeReason      string `json:"revoke_reason"`
}

// SyncService aplica estado fiscal del facturador en la BD tenant del ERP.
type SyncService struct{}

func NewSyncService() *SyncService { return &SyncService{} }

func (s *SyncService) ApplyStatus(db *gorm.DB, p *StatusWebhookPayload) error {
	if p == nil || p.SaleID == 0 {
		return errors.New("sale_id requerido")
	}

	pipeline, outage := mapFiscalStatusToPipeline(p.Status, p.SunatCode, p.SunatMessage)

	var inv database.TenantInvoice
	err := db.Where("sale_id = ?", p.SaleID).First(&inv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		inv = database.TenantInvoice{
			SaleID:         p.SaleID,
			ExternalID:     p.DocumentUUID,
			PipelineStatus: pipeline,
			JobStatus:      billingstate.JobStatusFromPipeline(pipeline),
			SunatStatus:    billingstate.LegacySunatStatus(pipeline),
		}
		if err := db.Create(&inv).Error; err != nil {
			if reloadErr := db.Where("sale_id = ?", p.SaleID).First(&inv).Error; reloadErr != nil {
				return fmt.Errorf("tenant_invoices upsert sale_id=%d: %w", p.SaleID, err)
			}
		}
	} else if err != nil {
		return err
	}

	now := time.Now()
	currentPipeline := billingstate.NormalizePipeline(inv.PipelineStatus)
	// Un reenvío de un comprobante ya aceptado/observado responde 1033 («registrado previamente»): eso confirma que existe,
	// no lo invalida. No se baja a «rechazado» ni se pisan su mensaje, CDR ni notas (caso B001-4..6, dic-2026).
	revoked := p.AcceptanceRevoked && pipeline == billingstate.SUNAT_REJECTED
	if revoked {
		slog.Warn("fiscal_status_acceptance_revoked", "sale_id", p.SaleID, "previous", currentPipeline, "reason", p.RevokeReason)
	}
	if !revoked && billingstate.KeepConfirmedAgainst(currentPipeline, pipeline, p.SunatCode, p.SunatMessage) {
		slog.Warn("fiscal_status_ignored_already_registered_rejection", "sale_id", p.SaleID, "current", currentPipeline, "code", p.SunatCode)
		return nil
	}
	// Un falso «rechazado»/«error» causado por una caída de SUNAT sí puede volver a «enviado» (y luego a «aceptado»).
	if !revoked && !billingstate.CanApplyFiscal(currentPipeline, pipeline, outage) {
		pipeline = currentPipeline
	}

	inv.ExternalID = p.DocumentUUID
	inv.PipelineStatus = pipeline
	inv.JobStatus = billingstate.JobStatusFromPipeline(pipeline)
	inv.SunatStatus = billingstate.LegacySunatStatus(pipeline)
	if p.SunatMessage != "" {
		inv.SunatMessage = p.SunatMessage
	}
	if p.SunatCode != "" {
		inv.SunatCDRCode = p.SunatCode
	}
	if len(p.SunatCDRNotes) > 0 && string(p.SunatCDRNotes) != "null" {
		inv.SunatCDRNotes = string(p.SunatCDRNotes)
	}
	if p.Hash != "" {
		inv.SunatHash = p.Hash
	}
	if p.XMLSignedURL != "" {
		inv.XMLURL = p.XMLSignedURL
	} else if p.XMLURL != "" {
		inv.XMLURL = p.XMLURL
	}
	if p.CDRURL != "" {
		inv.CDRURL = p.CDRURL
	}
	if p.PDFURL != "" {
		inv.PDFURL = p.PDFURL
	}
	if revoked {
		// La aceptación era falsa: no queda CDR ni notas de ese CDR en la venta.
		inv.CDRURL = ""
		inv.SunatCDRNotes = ""
	}
	if p.RetryCount > 0 {
		inv.RetryCount = p.RetryCount
	}
	if pipeline != billingstate.DRAFT && pipeline != billingstate.PENDING_QUEUE {
		if inv.SentAt == nil {
			inv.SentAt = &now
		}
		inv.ResponseAt = &now
	}

	if err := db.Save(&inv).Error; err != nil {
		return err
	}
	return billingstate.SyncSaleBillingStatus(db, p.SaleID, pipeline)
}

// mapFiscalStatusToPipeline traduce el estado del facturador al pipeline. Ver billingstate.PipelineFromFiscal: una caída
// de SUNAT/red o un veredicto pendiente nunca se marca como «rechazado».
func mapFiscalStatusToPipeline(status, sunatCode, sunatMessage string) (pipeline string, outage bool) {
	return billingstate.PipelineFromFiscal(status, sunatCode, sunatMessage)
}

func isSunatObservedCode(code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	n, err := strconv.Atoi(code)
	if err != nil {
		return false
	}
	return n >= 4000
}
