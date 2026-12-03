package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

var errCatalogImageRejected = errors.New("catalog encoder rejected the image")

const (
	ProductionCatalogImageCollection = "catalog_images_v1"
	CatalogImageEncoderModel         = "openai/clip-vit-base-patch32"
	CatalogImageEncoderRevision      = "3d74acf9a28c67741b2f4f2ea7635f0aaf6f0268"
	CatalogImageVectorDimension      = 512
)

type CatalogImageEncoder struct {
	endpoint string
	client   *http.Client
}

type CatalogImageEmbedding struct {
	Vector     []float32 `json:"vector"`
	Appearance string    `json:"appearance,omitempty"`
}

// NewCatalogImageEncoder restricts image bytes to the private local encoder.
func NewCatalogImageEncoder(endpoint string) (*CatalogImageEncoder, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "/embed" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("catalog encoder requires an HTTP /embed URL on numeric loopback")
	}
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("catalog encoder host must be numeric loopback")
	}
	client := &http.Client{
		Timeout:       15 * time.Second,
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &CatalogImageEncoder{endpoint: u.String(), client: client}, nil
}

// Embed validates that the local runtime uses the exact same model as the index.
func (e *CatalogImageEncoder) Embed(ctx context.Context, data []byte, mediaType string) (CatalogImageEmbedding, error) {
	var embedding struct {
		CatalogImageEmbedding
		Model    string `json:"model"`
		Revision string `json:"revision"`
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(data))
	if err != nil {
		return CatalogImageEmbedding{}, err
	}
	request.Header.Set("Content-Type", mediaType)
	response, err := e.client.Do(request)
	if err != nil {
		return CatalogImageEmbedding{}, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusRequestEntityTooLarge {
		return CatalogImageEmbedding{}, fmt.Errorf("%w (HTTP %d)", errCatalogImageRejected, response.StatusCode)
	}
	if response.StatusCode != http.StatusOK {
		return CatalogImageEmbedding{}, fmt.Errorf("catalog encoder returned HTTP %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&embedding); err != nil {
		return CatalogImageEmbedding{}, fmt.Errorf("decode catalog embedding: %w", err)
	}
	if embedding.Model != CatalogImageEncoderModel || embedding.Revision != CatalogImageEncoderRevision || len(embedding.Vector) != CatalogImageVectorDimension {
		return CatalogImageEmbedding{}, fmt.Errorf("catalog encoder model, revision, or dimension does not match the index")
	}
	if err := validateCatalogImageVector(embedding.Vector); err != nil {
		return CatalogImageEmbedding{}, err
	}
	if embedding.Appearance != "" && decodeCatalogAppearance(embedding.Appearance) == nil {
		return CatalogImageEmbedding{}, fmt.Errorf("catalog encoder returned invalid appearance data")
	}
	return embedding.CatalogImageEmbedding, nil
}
