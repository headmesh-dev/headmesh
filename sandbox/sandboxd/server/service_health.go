package server

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/headmesh-dev/headmesh/sandbox/sandboxd/authn"
)

type serviceHealthInput struct {
	Service string `json:"service,omitempty" jsonschema:"Configured service name. Omit to list approved services."`
}

type serviceHealthResult struct {
	Services   []string `json:"services,omitempty"`
	Service    string   `json:"service,omitempty"`
	State      string   `json:"state,omitempty"`
	HTTPStatus int      `json:"http_status,omitempty"`
}

func (s *Server) registerServiceHealthTool() {
	const name = "private_service_status"
	const title = "Check a private service"
	const probeTimeout = 5 * time.Second

	approved := maps.Clone(s.cfg.Mode.Regular.ServiceHealth)
	s.serviceHealthClient = &http.Client{
		Transport: &http.Transport{
			DisableCompression: true, IdleConnTimeout: 30 * time.Second,
			MaxIdleConnsPerHost: 2, MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       probeTimeout,
	}

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        name,
		Title:       title,
		Description: "List operator-approved private services or check the readiness and HTTP status of one configured service.",
		Annotations: &mcp.ToolAnnotations{
			Title: title, ReadOnlyHint: true, DestructiveHint: boolPtr(false),
			IdempotentHint: true, OpenWorldHint: boolPtr(false),
		},
	}, wrapTool(s, name, authn.ScopeRead, func(serviceHealthInput) time.Duration { return probeTimeout },
		func(ctx context.Context, _ authn.Caller, in serviceHealthInput) (serviceHealthResult, error) {
			if in.Service == "" {
				return serviceHealthResult{Services: slices.Sorted(maps.Keys(approved))}, nil
			}
			target := approved[in.Service]
			if target == "" {
				return serviceHealthResult{}, errors.New("service is not configured for this sandbox")
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
			if err != nil {
				return serviceHealthResult{}, errors.New("invalid configured health route")
			}
			result := serviceHealthResult{Service: in.Service, State: "unreachable"}
			response, err := s.serviceHealthClient.Do(request)
			if err != nil {
				return result, nil
			}
			_ = response.Body.Close()
			result.HTTPStatus = response.StatusCode
			result.State = "not_ready"
			if response.StatusCode >= 200 && response.StatusCode < 300 {
				result.State = "ready"
			}
			return result, nil
		}))
}
