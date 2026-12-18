/*
 * Copyright 2026 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package service

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	pipelineLib "github.com/SENERGY-Platform/analytics-pipeline/lib"
	"github.com/SENERGY-Platform/analytics-serving/lib"
	"github.com/SENERGY-Platform/analytics-serving/pkg/config"
	"github.com/SENERGY-Platform/analytics-serving/pkg/util"
)

const filterTestToken = "Bearer secret-token"

// registryStub serves the pipelines it holds to every user and records the ids it was asked for. The pipeline
// "broken" makes the registry fail.
type registryStub struct {
	pipelines   map[string]pipelineLib.Pipeline
	accessIds   []string
	pipelineIds []string
}

func (r *registryStub) UserHasPipelineAccess(id string, _ string) (bool, error) {
	r.accessIds = append(r.accessIds, id)
	if id == "broken" {
		return false, errors.New("pipeline registry unavailable")
	}
	_, ok := r.pipelines[id]
	return ok, nil
}

func (r *registryStub) GetPipeline(id string, _ string) (pipelineLib.Pipeline, bool, error) {
	r.pipelineIds = append(r.pipelineIds, id)
	if id == "broken" {
		return pipelineLib.Pipeline{}, false, errors.New("pipeline registry unavailable")
	}
	pipeline, ok := r.pipelines[id]
	return pipeline, ok, nil
}

func newRegistryStub() *registryStub {
	return &registryStub{pipelines: map[string]pipelineLib.Pipeline{
		"pipe": {Id: "pipe", Operators: []pipelineLib.Operator{{Id: "op", OperatorId: "image"}}},
	}}
}

// captureLog lets util.Logger write into the returned buffer until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	previous := util.Logger
	util.Logger = slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Cleanup(func() { util.Logger = previous })
	return buf
}

func operatorRequest(filter string) *lib.ServingRequest {
	return &lib.ServingRequest{FilterType: "operatorId", Filter: filter}
}

// A filter with more than two parts was accepted before SNRGY-2174 and keeps working: the export worker reads the
// first two parts.
func TestSplitOperatorFilter(t *testing.T) {
	for _, filter := range []string{"pipe:op", "pipe:op:x", "pipe:op:"} {
		pipelineId, operatorId, ok := splitOperatorFilter(filter)
		if !ok || pipelineId != "pipe" || operatorId != "op" {
			t.Errorf("splitOperatorFilter(%q) = %q, %q, %v; want pipe, op", filter, pipelineId, operatorId, ok)
		}
	}
	for _, filter := range []string{"", "pipe", ":", "pipe:", ":op", "pipe::op"} {
		if _, _, ok := splitOperatorFilter(filter); ok {
			t.Errorf("splitOperatorFilter(%q) accepted a malformed filter", filter)
		}
	}
}

func TestOperatorFilterWithMorePartsKeepsWorking(t *testing.T) {
	registry := newRegistryStub()
	f := &Serving{pipelineService: registry, swappedFilterIdHandling: config.SwappedFilterIdReject}
	req := operatorRequest("pipe:op:x")
	access, err := f.userHasSourceAccess(req, filterTestToken)
	if !access || err != nil {
		t.Fatalf("got %v, %v; want access", access, err)
	}
	if req.Filter != "pipe:op:x" || len(registry.accessIds) != 1 || registry.accessIds[0] != "pipe" {
		t.Errorf("filter %q, registry asked for %v; want the unchanged filter and only the access to pipe", req.Filter, registry.accessIds)
	}
}

func TestOperatorFilterInOrderAsksTheRegistryOnce(t *testing.T) {
	registry := newRegistryStub()
	f := &Serving{pipelineService: registry, swappedFilterIdHandling: config.SwappedFilterIdCorrect}
	req := operatorRequest("pipe:op")
	access, err := f.userHasSourceAccess(req, filterTestToken)
	if !access || err != nil {
		t.Fatalf("got %v, %v; want access", access, err)
	}
	if req.Filter != "pipe:op" {
		t.Errorf("filter changed to %q", req.Filter)
	}
	if len(registry.accessIds) != 1 || len(registry.pipelineIds) != 0 {
		t.Errorf("registry asked for access %v and pipelines %v, want only the access to pipe", registry.accessIds, registry.pipelineIds)
	}
}

func TestMalformedOperatorFilterIsAnInputError(t *testing.T) {
	for _, filter := range []string{"pipe", "pipe:", ":op", "pipe::op"} {
		t.Run(filter, func(t *testing.T) {
			registry := newRegistryStub()
			f := &Serving{pipelineService: registry, swappedFilterIdHandling: config.SwappedFilterIdReject}
			access, err := f.userHasSourceAccess(operatorRequest(filter), filterTestToken)
			var inputErr *InputError
			if access || !errors.As(err, &inputErr) || inputErr.Field != "Filter" {
				t.Fatalf("got %v, %v; want an InputError on Filter", access, err)
			}
			if !strings.Contains(inputErr.Message, "'<pipeline id>:<operator id>'") {
				t.Errorf("message %q does not name the expected form", inputErr.Message)
			}
			if len(registry.accessIds)+len(registry.pipelineIds) != 0 {
				t.Errorf("registry asked for %v and %v, want no request", registry.accessIds, registry.pipelineIds)
			}
		})
	}
}

func TestSwappedOperatorFilterIsRejected(t *testing.T) {
	logged := captureLog(t)
	f := &Serving{pipelineService: newRegistryStub(), swappedFilterIdHandling: config.SwappedFilterIdReject}
	req := operatorRequest("op:pipe")
	access, err := f.userHasSourceAccess(req, filterTestToken)
	var inputErr *InputError
	if access || !errors.As(err, &inputErr) || inputErr.Field != "Filter" {
		t.Fatalf("got %v, %v; want an InputError on Filter", access, err)
	}
	want := `Filter "op:pipe" looks like "<operator id>:<pipeline id>"; this field expects "<pipeline id>:<operator id>"`
	if inputErr.Message != want {
		t.Errorf("message %q, want %q", inputErr.Message, want)
	}
	if errors.Is(err, ErrSourceAccessDenied) {
		t.Errorf("a swapped filter is answered as a denial: %v", err)
	}
	if req.Filter != "op:pipe" {
		t.Errorf("filter changed to %q", req.Filter)
	}
	assertSwapWarning(t, logged, `"handling":"reject"`)
}

func TestSwappedOperatorFilterIsCorrected(t *testing.T) {
	logged := captureLog(t)
	f := &Serving{pipelineService: newRegistryStub(), swappedFilterIdHandling: config.SwappedFilterIdCorrect}
	req := operatorRequest("op:pipe")
	access, err := f.userHasSourceAccess(req, filterTestToken)
	if !access || err != nil {
		t.Fatalf("got %v, %v; want access", access, err)
	}
	if req.Filter != "pipe:op" {
		t.Errorf("filter %q, want the corrected pipe:op", req.Filter)
	}
	assertSwapWarning(t, logged, `"handling":"correct"`, `"corrected_filter":"pipe:op"`)
}

func TestSwappedOperatorFilterWithMorePartsKeepsTheRest(t *testing.T) {
	captureLog(t)
	f := &Serving{pipelineService: newRegistryStub(), swappedFilterIdHandling: config.SwappedFilterIdCorrect}
	req := operatorRequest("op:pipe:x")
	access, err := f.userHasSourceAccess(req, filterTestToken)
	if !access || err != nil {
		t.Fatalf("got %v, %v; want access", access, err)
	}
	if req.Filter != "pipe:op:x" {
		t.Errorf("filter %q, want pipe:op:x", req.Filter)
	}
}

// assertSwapWarning checks for one WARN entry naming the received filter and the given attributes, and that the
// token stays out of the log.
func assertSwapWarning(t *testing.T, logged *bytes.Buffer, attributes ...string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("log %q, want one entry", logged.String())
	}
	for _, want := range append([]string{`"level":"WARN"`, `"filter":"op:pipe"`}, attributes...) {
		if !strings.Contains(lines[0], want) {
			t.Errorf("log entry %s lacks %s", lines[0], want)
		}
	}
	if strings.Contains(logged.String(), "secret-token") {
		t.Errorf("log contains the token: %s", logged.String())
	}
}

func TestOperatorFilterWithoutAnyReadingKeepsTheDenial(t *testing.T) {
	cases := map[string]string{
		"unknown parts": "a:b",
		"second part a pipeline, no such operator":              "other:pipe",
		"operator id of the pipeline used as the operator part": "image:pipe",
	}
	for name, filter := range cases {
		t.Run(name, func(t *testing.T) {
			f := &Serving{pipelineService: newRegistryStub(), swappedFilterIdHandling: config.SwappedFilterIdCorrect}
			req := operatorRequest(filter)
			access, err := f.userHasSourceAccess(req, filterTestToken)
			if access || !errors.Is(err, ErrSourceAccessDenied) {
				t.Fatalf("got %v, %v; want the denial", access, err)
			}
			if err.Error() != "serving - user does not have the rights to access the pipeline: source access denied" {
				t.Errorf("denial changed to %q", err)
			}
			if req.Filter != filter {
				t.Errorf("filter changed to %q", req.Filter)
			}
		})
	}
}

// The probe only explains a denial; a registry failing on it must not turn the denial into a server error.
func TestFailingRegistryOnTheSwapProbeKeepsTheDenial(t *testing.T) {
	logged := captureLog(t)
	f := &Serving{pipelineService: newRegistryStub(), swappedFilterIdHandling: config.SwappedFilterIdCorrect}
	req := operatorRequest("op:broken")
	access, err := f.userHasSourceAccess(req, filterTestToken)
	if access || !errors.Is(err, ErrSourceAccessDenied) {
		t.Fatalf("got %v, %v; want the denial", access, err)
	}
	var failed *FailedStep
	var inputErr *InputError
	if errors.As(err, &failed) || errors.As(err, &inputErr) {
		t.Errorf("a failed probe is answered as %v", err)
	}
	if req.Filter != "op:broken" {
		t.Errorf("filter changed to %q", req.Filter)
	}
	entry := strings.TrimSpace(logged.String())
	if strings.Count(entry, "\n") != 0 || !strings.Contains(entry, `"level":"WARN"`) || !strings.Contains(entry, `"filter":"op:broken"`) || !strings.Contains(entry, "pipeline registry unavailable") {
		t.Errorf("log %s, want one WARN entry with the filter and the cause", entry)
	}
	if strings.Contains(entry, "secret-token") {
		t.Errorf("log contains the token: %s", entry)
	}
}

func TestFailingRegistryOnTheFirstReadingSkipsTheSwapProbe(t *testing.T) {
	registry := newRegistryStub()
	f := &Serving{pipelineService: registry, swappedFilterIdHandling: config.SwappedFilterIdCorrect}
	access, err := f.userHasSourceAccess(operatorRequest("broken:pipe"), filterTestToken)
	var failed *FailedStep
	if access || !errors.As(err, &failed) || failed.Step != "could not check the access to the pipeline broken" {
		t.Fatalf("got %v, %v; want the FailedStep of the first check", access, err)
	}
	if len(registry.pipelineIds) != 0 {
		t.Errorf("registry asked for the pipelines %v, want no probe", registry.pipelineIds)
	}
}

func TestNewServingRejectsUnknownSwappedFilterIdHandling(t *testing.T) {
	for _, handling := range []string{"", "ignore"} {
		if _, err := NewServing(nil, nil, nil, nil, "", nil, "-", 0, handling); err == nil {
			t.Errorf("NewServing accepted the handling %q", handling)
		}
	}
}
