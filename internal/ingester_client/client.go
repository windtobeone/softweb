package ingester_client

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/service"
)

type IngesterClient struct {
	eb     bus.EventBus
	cfg    *config.Config
	client *http.Client
}

func NewIngesterClient(eb bus.EventBus, cfg *config.Config) *IngesterClient {
	c := &IngesterClient{
		eb:  eb,
		cfg: cfg,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}

	if eb != nil {
		eb.Subscribe(bus.EventDownloadSucceed, c.handleDownloadSucceed)
	}

	return c
}

func (c *IngesterClient) handleDownloadSucceed(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.DownloadSuccessPayload)
	if !ok || payload == nil || payload.LocalFilePath == "" {
		return nil
	}

	ingestURL := c.cfg.Webhook.SoftWebIngestURL
	if ingestURL == "" {
		return nil
	}

	reqBody := service.IngestPackageRequest{
		SoftwareName:     payload.SoftwareName,
		Source:           payload.Source,
		SourceSoftwareID: payload.SoftwareID,
		CategoryName:     payload.CategoryName,
		CategoryID:    payload.CategoryID,
		Version:       payload.Version,
		OS:            payload.OS,
		Arch:          payload.Arch,
		SHA256:        payload.SHA256,
		SizeBytes:     payload.SizeBytes,
		LocalFilePath: payload.LocalFilePath,
		LocalFileName: payload.LocalFileName,
		IconURL:       payload.IconURL,
		Changelog:     payload.Changelog,
		PublishTime:   payload.PublishTime,
		TagType:       1,
	}


	data, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ingestURL, bytes.NewReader(data))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if c.cfg.Webhook.InternalSecret != "" {
		req.Header.Set("X-Internal-Secret", c.cfg.Webhook.InternalSecret)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		log.Printf("[IngesterClient] Warning: Failed to send ingest webhook to SoftWeb (%s): %v", ingestURL, err)
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		log.Printf("[IngesterClient] SoftWeb notified successfully for [%s %s]", payload.SoftwareName, payload.Version)
	} else {
		log.Printf("[IngesterClient] Warning: SoftWeb ingest returned HTTP status: %s", resp.Status)
	}

	return nil
}
