package service

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/v2rayA/v2rayA/common"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/kernel/serverObj"
)

const OutboundJSONFormat = "jsonOutbounds"
const previewLifetime = 15 * time.Minute

type ImportPreview struct {
	Items    []JSONOutboundItem `json:"items"`
	Revision string             `json:"revision"`
}

var (
	errJSONMode      = errors.New("json_mode")
	errJSONSelection = errors.New("json_selection")
	errJSONExpired   = errors.New("json_expired")
	errJSONStore     = errors.New("json_store")
)

func PreviewImport(req ImportRequest) (ImportPreview, error) {
	if req.SelectedIndexes != nil || req.Revision != "" {
		return ImportPreview{}, errJSONMode
	}
	preview, _, err := convertJSONOutbounds(req, time.Now().Unix())
	return preview, err
}

func convertJSONOutbounds(req ImportRequest, issued int64) (ImportPreview, []serverObj.ServerObj, error) {
	var preview ImportPreview
	if req.Format != OutboundJSONFormat || !req.Content || req.Which != nil || req.CheckRevision != "" || req.Password != "" || req.AgePassword != "" || req.Remarks != nil || req.NodeDNS != nil {
		return preview, nil, errJSONMode
	}
	list, err := decodeOutboundArray(req.URL)
	if err != nil {
		return preview, nil, err
	}
	setting := configure.GetSettingNotNil()
	nodes := make([]serverObj.ServerObj, len(list))
	preview.Items = make([]JSONOutboundItem, len(list))
	for i, raw := range list {
		item := &preview.Items[i]
		item.Index = i + 1
		node, reason := item.convert(raw)
		if reason != "" {
			item.Reason = reason
			continue
		}
		// Validate the native outbound offline, including the configured
		// backend. This path must never execute a core or plugin.
		if _, err := offlineOutbound(node, setting); err != nil {
			item.Reason = "invalid"
			continue
		}
		check := inspectNode(node, setting)
		if check.Severity != "ok" {
			item.Warning = &ImportWarning{Code: check.Code, Severity: check.Severity, Field: check.Field, Index: item.Index}
		}
		item.Importable = true
		nodes[i] = node
	}
	// Bind the exact local text (including credentials), the reviewed rows
	// and the issue time without keeping the configuration on the server.
	stamp := strconv.FormatInt(issued, 10)
	mac := common.NewPreviewRevision("json-outbounds-v1")
	io.WriteString(mac, stamp+"\x00")
	io.WriteString(mac, req.URL)
	mac.Write([]byte{0})
	if err := json.NewEncoder(mac).Encode(preview.Items); err != nil {
		return ImportPreview{}, nil, errJSONInvalid
	}
	preview.Revision = stamp + "." + hex.EncodeToString(mac.Sum(nil))
	return preview, nodes, nil
}

func importJSONOutbounds(ctx context.Context, req ImportRequest) (ImportResult, error) {
	report := ImportResult{Reasons: []string{}}
	if req.Format != OutboundJSONFormat || !req.Content {
		return report, errJSONMode
	}
	if len(req.SelectedIndexes) == 0 || len(req.SelectedIndexes) > maxOutboundEntries {
		return report, errJSONSelection
	}
	stamp, _, ok := strings.Cut(req.Revision, ".")
	issued, err := strconv.ParseInt(stamp, 10, 64)
	now := time.Now()
	if !ok || err != nil || issued > now.Unix() || issued < now.Add(-previewLifetime).Unix() {
		return report, errJSONExpired
	}
	preview, nodes, err := convertJSONOutbounds(req, issued)
	if err != nil {
		return report, err
	}
	if !hmac.Equal([]byte(req.Revision), []byte(preview.Revision)) {
		return report, errJSONExpired
	}
	selected := make([]bool, len(nodes))
	for _, index := range req.SelectedIndexes {
		if index < 1 || index > len(nodes) || selected[index-1] || nodes[index-1] == nil {
			return report, errJSONSelection
		}
		selected[index-1] = true
	}
	// Preserve file order even if checkboxes were selected in reverse order.
	rows := make([]*configure.ServerRaw, 0, len(req.SelectedIndexes))
	for i, item := range preview.Items {
		if !selected[i] {
			continue
		}
		rows = append(rows, &configure.ServerRaw{ServerObj: nodes[i]})
		if item.Warning != nil && len(report.Warnings) < maxImportReasons {
			report.Warnings = append(report.Warnings, *item.Warning)
		}
	}
	// AppendServers uses a single SQLite statement for the complete batch.
	err = commitImport(ctx, func() error { return configure.AppendServers(rows) })
	if err != nil {
		if ctx.Err() != nil {
			return ImportResult{}, ctx.Err()
		}
		return ImportResult{}, errJSONStore
	}
	report.Imported = len(rows)
	AutoBackup()
	return report, nil
}
