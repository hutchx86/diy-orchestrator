package plugin

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"

	"github.com/hutchx86/diy-orchestrator/integrations"
)

// Handler is the base a sidecar implements. Providers must return the
// capability names it supports; the core checks them against the manifest.
type Handler interface {
	Providers() []string
}

// The optional handler interfaces mirror the core provider interfaces, with the
// plugin-facing Project snapshot instead of the store view.
type EntityMetaHandler interface {
	EntityMeta(Project) (string, int)
}

type PanelsHandler interface {
	Panels(Project) []integrations.Panel
}

type SitesHandler interface {
	Sites(Project) []integrations.Site
	Exposure(Project, integrations.Site) integrations.ExposureView
	Routes(Project, integrations.Site) []integrations.RouteView
}

type CamerasHandler interface {
	Cameras(Project) []integrations.Camera
	ApplyCameraNames([]integrations.Camera, map[string]string)
}

type InferenceHandler interface {
	Inference(Project) *integrations.Inference
}

// Serve reads requests from in and writes responses to out. It returns when the
// stream closes.
func Serve(handler Handler, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), 32<<20)
	encoder := json.NewEncoder(out)
	for scanner.Scan() {
		var req request
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			if err := encoder.Encode(response{Error: &RemoteError{Code: 1, Message: "invalid request: " + err.Error()}}); err != nil {
				return err
			}
			continue
		}
		result, err := dispatch(handler, req)
		resp := response{ID: req.ID}
		if err != nil {
			resp.Error = &RemoteError{Code: 1, Message: err.Error()}
		} else {
			body, marshalErr := json.Marshal(result)
			if marshalErr != nil {
				resp.Error = &RemoteError{Code: 1, Message: "encode result: " + marshalErr.Error()}
			} else {
				resp.Result = body
			}
		}
		if err := encoder.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func dispatch(handler Handler, req request) (result any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic: %v", recovered)
		}
	}()
	switch req.Method {
	case MethodDescribe:
		return DescribeResult{Contract: Contract, Providers: handler.Providers()}, nil
	case MethodEntityMeta:
		provider, ok := handler.(EntityMetaHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params EntityMetaParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		label, count := provider.EntityMeta(params.Project)
		return EntityMetaResult{Label: label, Count: count}, nil
	case MethodPanels:
		provider, ok := handler.(PanelsHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params PanelsParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		return PanelsResult{Panels: provider.Panels(params.Project)}, nil
	case MethodSites:
		provider, ok := handler.(SitesHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params SitesParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		return SitesResult{Sites: provider.Sites(params.Project)}, nil
	case MethodExposure:
		provider, ok := handler.(SitesHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params ExposureParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		return ExposureResult{View: provider.Exposure(params.Project, params.Site)}, nil
	case MethodRoutes:
		provider, ok := handler.(SitesHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params RoutesParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		return RoutesResult{Routes: provider.Routes(params.Project, params.Site)}, nil
	case MethodCameras:
		provider, ok := handler.(CamerasHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params CamerasParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		return CamerasResult{Cameras: provider.Cameras(params.Project)}, nil
	case MethodApplyCameraNames:
		provider, ok := handler.(CamerasHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params ApplyCameraNamesParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		provider.ApplyCameraNames(params.Cameras, params.Names)
		return CamerasResult{Cameras: params.Cameras}, nil
	case MethodInference:
		provider, ok := handler.(InferenceHandler)
		if !ok {
			return nil, fmt.Errorf("provider not implemented")
		}
		var params InferenceParams
		if err := decodeParams(req.Params, &params); err != nil {
			return nil, err
		}
		return InferenceResult{Inference: provider.Inference(params.Project)}, nil
	default:
		return nil, fmt.Errorf("unknown method %q", req.Method)
	}
}

func decodeParams(raw json.RawMessage, target any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, target)
}
