package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"vyshbuild/internal/api"
)

type Client struct {
	name string
	base string
	http *http.Client
}

type Failure struct {
	Status  int
	Message string
}

func (f *Failure) Error() string { return f.Message }

func New(name, base string, httpClient *http.Client) Client {
	return Client{name: name, base: strings.TrimRight(base, "/"), http: httpClient}
}

func (c Client) Open(ctx context.Context, method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, &Failure{http.StatusBadGateway, c.name + ": неверный адрес сервиса"}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, c.transportError(err)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	var problem api.Problem
	_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&problem)
	if res.StatusCode >= 400 && res.StatusCode < 500 && problem.Message != "" {
		return nil, &Failure{res.StatusCode, problem.Message}
	}
	switch res.StatusCode {
	case http.StatusServiceUnavailable:
		message := c.name + ": сервис недоступен"
		if problem.Message != "" {
			message = c.name + ": " + problem.Message
		}
		return nil, &Failure{http.StatusServiceUnavailable, message}
	case http.StatusGatewayTimeout:
		return nil, &Failure{http.StatusGatewayTimeout, c.name + ": истекло время ожидания"}
	default:
		return nil, &Failure{http.StatusBadGateway, fmt.Sprintf("%s: ответ HTTP %d", c.name, res.StatusCode)}
	}
}

func (c Client) JSON(ctx context.Context, method, path, contentType string, body io.Reader, out any) error {
	res, err := c.Open(ctx, method, path, contentType, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			return err
		}
		var networkError net.Error
		if errors.As(err, &networkError) || errors.Is(err, context.DeadlineExceeded) {
			return c.transportError(err)
		}
		return &Failure{http.StatusBadGateway, c.name + ": некорректный JSON"}
	}
	return nil
}

func (c Client) Artifact(ctx context.Context, path string) ([]byte, error) {
	res, err := c.Open(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, api.MaxArtifactSize+1))
	if err != nil {
		return nil, c.transportError(err)
	}
	if len(data) > api.MaxArtifactSize {
		return nil, &Failure{http.StatusBadGateway, c.name + ": артефакт превышает допустимый размер"}
	}
	return data, nil
}

func (c Client) transportError(err error) error {
	var oversized *http.MaxBytesError
	if errors.As(err, &oversized) {
		return err
	}
	var networkError net.Error
	if errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &networkError) && networkError.Timeout()) {
		return &Failure{http.StatusGatewayTimeout, c.name + ": истекло время ожидания"}
	}
	return &Failure{http.StatusServiceUnavailable, c.name + ": сервис недоступен"}
}
