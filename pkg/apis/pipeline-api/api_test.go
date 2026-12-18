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

package pipeline_api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUserHasPipelineAccess(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		hasAccess bool
		wantErr   bool
	}{
		{"own pipeline", http.StatusOK, `{"id":"pipe-1"}`, true, false},
		{"another pipeline", http.StatusOK, `{"id":"pipe-2"}`, false, false},
		{"forbidden", http.StatusForbidden, `{"error":"forbidden"}`, false, false},
		{"not found", http.StatusNotFound, `{"error":"not found"}`, false, false},
		{"registry fails", http.StatusInternalServerError, `oops`, false, true},
		{"unparsable", http.StatusOK, `not json`, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/pipeline/pipe-1" || r.Header.Get("Authorization") != "Bearer token" {
					t.Errorf("unexpected request %s %q", r.URL.Path, r.Header.Get("Authorization"))
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer server.Close()
			hasAccess, err := NewPipelineApi(server.URL).UserHasPipelineAccess("pipe-1", "Bearer token")
			if hasAccess != c.hasAccess || (err != nil) != c.wantErr {
				t.Errorf("got %v, %v", hasAccess, err)
			}
		})
	}
}

// Before SNRGY-3440 the status of a missing response was read first, which panicked.
func TestUserHasPipelineAccessUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	hasAccess, err := NewPipelineApi(url).UserHasPipelineAccess("pipe-1", "Bearer token")
	if hasAccess || err == nil {
		t.Errorf("got %v, %v", hasAccess, err)
	}
}

// SNRGY-2174: the check for a swapped filter needs the operators of the pipeline.
func TestGetPipelineReturnsTheOperators(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pipeline/pipe-1" || r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("unexpected request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"id":"pipe-1","operators":[{"id":"op-1","operatorId":"image-1"},{"id":"op-2"}]}`))
	}))
	defer server.Close()

	pipe, hasAccess, err := NewPipelineApi(server.URL).GetPipeline("pipe-1", "Bearer token")
	if err != nil || !hasAccess {
		t.Fatalf("got %v, %v", hasAccess, err)
	}
	if len(pipe.Operators) != 2 || pipe.Operators[0].Id != "op-1" || pipe.Operators[1].Id != "op-2" {
		t.Errorf("operators %+v, want op-1 and op-2", pipe.Operators)
	}
}

func TestGetPipelineOfAnotherIdIsNoAccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"pipe-2","operators":[{"id":"op-1"}]}`))
	}))
	defer server.Close()

	pipe, hasAccess, err := NewPipelineApi(server.URL).GetPipeline("pipe-1", "Bearer token")
	if err != nil || hasAccess || len(pipe.Operators) != 0 {
		t.Errorf("got %+v, %v, %v; want no pipeline, no access, no error", pipe, hasAccess, err)
	}
}
