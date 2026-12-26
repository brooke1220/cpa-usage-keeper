package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"cpa-usage-keeper/internal/entities"
	"cpa-usage-keeper/internal/helper"
	"cpa-usage-keeper/internal/service"
	"cpa-usage-keeper/internal/timeutil"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const maxCPAAPIKeyAliasLength = 128
const maxCPAAPIKeyAliasImportItems = 1000

type cpaAPIKeyResponse struct {
	ID             string  `json:"id"`
	KeyAlias       string  `json:"keyAlias"`
	DisplayKey     string  `json:"displayKey"`
	Label          string  `json:"label"`
	LastSyncedAt   *string `json:"lastSyncedAt"`
	SourceType     string  `json:"sourceType"`
	AccessProvider string  `json:"accessProvider"`
}

type cpaAPIKeyListResponse struct {
	Items []cpaAPIKeyResponse `json:"items"`
}

type cpaAPIKeySettingsResponse struct {
	cpaAPIKeyResponse
	APIKey          string   `json:"apiKey,omitempty"`
	CredentialCount int      `json:"credentialCount,omitempty"`
	CredentialTypes []string `json:"credentialTypes,omitempty"`
	CanViewDetail   *bool    `json:"canViewDetail,omitempty"`
	CanRefreshQuota *bool    `json:"canRefreshQuota,omitempty"`
}

type cpaAPIKeySettingsListResponse struct {
	Items               []cpaAPIKeySettingsResponse `json:"items"`
	HideAPIKeyPlaintext bool                        `json:"hideApiKeyPlaintext"`
}

type cpaAPIKeyOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type cpaAPIKeyOptionsResponse struct {
	Options []cpaAPIKeyOption `json:"options"`
}

type updateCPAAPIKeyAliasRequest struct {
	KeyAlias string `json:"keyAlias"`
}

// hiddenCPAAPIKeysPayload 与其他 Key 接口一致，ID 以字符串传输。
type hiddenCPAAPIKeysPayload struct {
	IDs []string `json:"ids"`
}

// hiddenCPAAPIKeysListResponse 附带已删除的 Key（只含脱敏展示信息），设置页才能隐藏它们的历史用量。
type hiddenCPAAPIKeysListResponse struct {
	hiddenCPAAPIKeysPayload
	DeletedKeys []cpaAPIKeyResponse `json:"deletedKeys"`
}

func toHiddenCPAAPIKeysResponse(ids []int64) hiddenCPAAPIKeysPayload {
	response := hiddenCPAAPIKeysPayload{IDs: make([]string, 0, len(ids))}
	for _, id := range ids {
		response.IDs = append(response.IDs, strconv.FormatInt(id, 10))
	}
	return response
}

func registerCPAAPIKeyRoutes(router gin.IRoutes, provider service.CPAAPIKeyProvider, usageProvider service.UsageProvider, hideAPIKeyPlaintext bool) {
	if access, ok := provider.(service.CredentialAccessProvider); ok {
		registerCredentialAccessRoutes(router, access)
	}
	router.GET("/usage/api-keys", func(c *gin.Context) {
		rows, err := listCPAAPIKeyRows(c, provider)
		if err != nil {
			return
		}
		c.JSON(http.StatusOK, cpaAPIKeyListResponse{Items: rows})
	})

	router.GET("/usage/api-keys/settings", func(c *gin.Context) {
		setNoStoreHeaders(c)
		rows, err := listCPAAPIKeySettingsRows(c, provider, hideAPIKeyPlaintext)
		if err != nil {
			return
		}
		c.JSON(http.StatusOK, cpaAPIKeySettingsListResponse{Items: rows, HideAPIKeyPlaintext: hideAPIKeyPlaintext})
	})

	router.GET("/usage/api-keys/options", func(c *gin.Context) {
		setNoStoreHeaders(c)
		if scope := strings.TrimSpace(c.Query("scope")); scope != "" {
			listScopedCPAAPIKeyOptions(c, usageProvider, scope)
			return
		}
		rows, err := listCPAAPIKeyOptionRows(c, provider)
		if err != nil {
			return
		}
		c.JSON(http.StatusOK, cpaAPIKeyOptionsResponse{Options: rows})
	})

	router.POST("/usage/api-keys/aliases/import", func(c *gin.Context) {
		importer, ok := provider.(service.CPAAPIKeyAliasImporter)
		if !ok {
			c.JSON(http.StatusNotImplemented, gin.H{"error": "api key alias importer is not configured"})
			return
		}
		var request struct {
			Items []struct {
				ID       string `json:"id"`
				KeyAlias string `json:"keyAlias"`
			} `json:"items"`
			Mode string `json:"mode"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
		mode := service.CPAAPIKeyAliasImportManual
		switch strings.TrimSpace(request.Mode) {
		case "", string(service.CPAAPIKeyAliasImportManual):
		case string(service.CPAAPIKeyAliasImportAuto):
			mode = service.CPAAPIKeyAliasImportAuto
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid alias import mode"})
			return
		}
		if len(request.Items) == 0 || len(request.Items) > maxCPAAPIKeyAliasImportItems {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid alias import item count"})
			return
		}
		aliases := make([]entities.CPAAPIKeyAlias, 0, len(request.Items))
		seen := make(map[int64]struct{}, len(request.Items))
		for _, item := range request.Items {
			id, err := strconv.ParseInt(strings.TrimSpace(item.ID), 10, 64)
			if err != nil || id <= 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid api key id"})
				return
			}
			if _, duplicate := seen[id]; duplicate {
				c.JSON(http.StatusBadRequest, gin.H{"error": "duplicate api key id"})
				return
			}
			seen[id] = struct{}{}
			name := strings.TrimSpace(item.KeyAlias)
			if name == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "api key alias is empty"})
				return
			}
			if err := validateCPAAPIKeyAlias(name); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			aliases = append(aliases, entities.CPAAPIKeyAlias{ID: id, KeyAlias: name})
		}
		rows, err := importer.ImportCPAAPIKeyAliases(c.Request.Context(), aliases, mode)
		if err != nil {
			writeInternalError(c, "import api key aliases failed", err)
			return
		}
		items := make([]cpaAPIKeyResponse, 0, len(rows))
		for _, row := range rows {
			items = append(items, toCPAAPIKeyResponse(row))
		}
		c.JSON(http.StatusOK, cpaAPIKeyListResponse{Items: items})
	})

	router.GET("/usage/api-keys/hidden", func(c *gin.Context) {
		setNoStoreHeaders(c)
		settings, ok := provider.(service.CPAAPIKeyHiddenSettings)
		if !ok {
			c.JSON(http.StatusNotImplemented, gin.H{"error": "hidden api key settings are not configured"})
			return
		}
		ids, err := settings.ListHiddenCPAAPIKeyIDs(c.Request.Context())
		if err != nil {
			writeInternalError(c, "list hidden api keys failed", err)
			return
		}
		deleted, err := settings.ListDeletedCPAAPIKeys(c.Request.Context())
		if err != nil {
			writeInternalError(c, "list deleted api keys failed", err)
			return
		}
		response := hiddenCPAAPIKeysListResponse{hiddenCPAAPIKeysPayload: toHiddenCPAAPIKeysResponse(ids), DeletedKeys: make([]cpaAPIKeyResponse, 0, len(deleted))}
		for _, row := range deleted {
			response.DeletedKeys = append(response.DeletedKeys, toCPAAPIKeyResponse(row))
		}
		c.JSON(http.StatusOK, response)
	})

	router.PUT("/usage/api-keys/hidden", func(c *gin.Context) {
		setNoStoreHeaders(c)
		settings, ok := provider.(service.CPAAPIKeyHiddenSettings)
		if !ok {
			c.JSON(http.StatusNotImplemented, gin.H{"error": "hidden api key settings are not configured"})
			return
		}
		var request hiddenCPAAPIKeysPayload
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		if err := c.ShouldBindJSON(&request); err != nil || request.IDs == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
		if len(request.IDs) > maxCPAAPIKeyAliasImportItems {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid hidden api key count"})
			return
		}
		ids := make([]int64, 0, len(request.IDs))
		for _, value := range request.IDs {
			id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil || id <= 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid api key id"})
				return
			}
			ids = append(ids, id)
		}
		saved, err := settings.UpdateHiddenCPAAPIKeyIDs(c.Request.Context(), ids)
		if err != nil {
			writeInternalError(c, "save hidden api keys failed", err)
			return
		}
		c.JSON(http.StatusOK, toHiddenCPAAPIKeysResponse(saved))
	})

	router.PATCH("/usage/api-keys/:id", func(c *gin.Context) {
		if provider == nil {
			c.JSON(http.StatusNotImplemented, gin.H{"error": "api key provider is not configured"})
			return
		}
		id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid api key id"})
			return
		}
		var request updateCPAAPIKeyAliasRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
		request.KeyAlias = strings.TrimSpace(request.KeyAlias)
		if err := validateCPAAPIKeyAlias(request.KeyAlias); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		row, err := provider.UpdateCPAAPIKeyAlias(c.Request.Context(), id, request.KeyAlias)
		if err != nil {
			if errors.Is(err, service.ErrInvalidID) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid api key id"})
				return
			}
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "api key not found"})
				return
			}
			writeInternalError(c, "update api key alias failed", err)
			return
		}
		c.JSON(http.StatusOK, toCPAAPIKeyResponse(row))
	})
}

func listCPAAPIKeyRows(c *gin.Context, provider service.CPAAPIKeyProvider) ([]cpaAPIKeyResponse, error) {
	if provider == nil {
		return []cpaAPIKeyResponse{}, nil
	}
	rows, err := provider.ListCPAAPIKeys(c.Request.Context())
	if err != nil {
		writeInternalError(c, "list api keys failed", err)
		return nil, err
	}
	response := make([]cpaAPIKeyResponse, 0, len(rows))
	for _, row := range rows {
		response = append(response, toCPAAPIKeyResponse(row))
	}
	return response, nil
}

func listCPAAPIKeySettingsRows(c *gin.Context, provider service.CPAAPIKeyProvider, hideAPIKeyPlaintext bool) ([]cpaAPIKeySettingsResponse, error) {
	if provider == nil {
		return []cpaAPIKeySettingsResponse{}, nil
	}
	rows, err := provider.ListCPAAPIKeys(c.Request.Context())
	if err != nil {
		writeInternalError(c, "list api key settings failed", err)
		return nil, err
	}
	var summaries map[int64]service.CredentialAccessSummary
	if access, ok := provider.(service.CredentialAccessProvider); ok {
		summaries, err = access.CredentialSummaries(c.Request.Context())
		if err != nil {
			writeCredentialAccessError(c, err)
			return nil, err
		}
	}
	response := make([]cpaAPIKeySettingsResponse, 0, len(rows))
	for _, row := range rows {
		item := toCPAAPIKeySettingsResponse(row, hideAPIKeyPlaintext)
		if item.SourceType == entities.CPAAPIKeySourceNative {
			item.CredentialCount = summaries[row.ID].Count
			item.CredentialTypes = summaries[row.ID].Types
			item.CanViewDetail = &row.CanViewIdentityDetail
			item.CanRefreshQuota = &row.CanRefreshQuota
		}
		response = append(response, item)
	}
	return response, nil
}

func listCPAAPIKeyOptionRows(c *gin.Context, provider service.CPAAPIKeyProvider) ([]cpaAPIKeyOption, error) {
	if provider == nil {
		return []cpaAPIKeyOption{}, nil
	}
	rows, err := provider.ListCPAAPIKeys(c.Request.Context())
	if err != nil {
		writeInternalError(c, "list api key options failed", err)
		return nil, err
	}
	response := make([]cpaAPIKeyOption, 0, len(rows))
	for _, row := range rows {
		response = append(response, toCPAAPIKeyOption(row))
	}
	return response, nil
}

func toCPAAPIKeyResponse(row entities.CPAAPIKey) cpaAPIKeyResponse {
	label := helper.CPAAPIKeyDisplayName(row)
	var lastSyncedAt *string
	if row.LastSyncedAt != nil {
		value := timeutil.FormatStorageTime(*row.LastSyncedAt)
		lastSyncedAt = &value
	}
	return cpaAPIKeyResponse{
		ID:             strconv.FormatInt(row.ID, 10),
		KeyAlias:       row.KeyAlias,
		DisplayKey:     helper.CPAAPIKeyMaskedDisplayKey(row),
		Label:          label,
		LastSyncedAt:   lastSyncedAt,
		SourceType:     cpaAPIKeySourceType(row),
		AccessProvider: row.AccessProvider,
	}
}

func toCPAAPIKeySettingsResponse(row entities.CPAAPIKey, hideAPIKeyPlaintext bool) cpaAPIKeySettingsResponse {
	response := cpaAPIKeySettingsResponse{cpaAPIKeyResponse: toCPAAPIKeyResponse(row)}
	if !hideAPIKeyPlaintext && response.SourceType == entities.CPAAPIKeySourceNative {
		response.APIKey = row.APIKey
	}
	return response
}

func cpaAPIKeySourceType(row entities.CPAAPIKey) string {
	if row.SourceType == entities.CPAAPIKeySourcePlugin {
		return entities.CPAAPIKeySourcePlugin
	}
	return entities.CPAAPIKeySourceNative
}

func toCPAAPIKeyOption(row entities.CPAAPIKey) cpaAPIKeyOption {
	label := helper.CPAAPIKeyDisplayName(row)
	return cpaAPIKeyOption{
		ID:    strconv.FormatInt(row.ID, 10),
		Label: label,
	}
}

func validateCPAAPIKeyAlias(value string) error {
	if len([]rune(value)) > maxCPAAPIKeyAliasLength {
		return errors.New("keyAlias is too long")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return errors.New("keyAlias cannot contain control characters")
		}
	}
	return nil
}
