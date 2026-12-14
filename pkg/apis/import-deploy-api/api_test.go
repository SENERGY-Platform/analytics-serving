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

package import_deploy_api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUserHasImportAccess(t *testing.T) {
	cases := []struct {
		status    int
		hasAccess bool
		wantErr   bool
	}{
		{http.StatusOK, true, false},
		{http.StatusForbidden, false, false},
		{http.StatusNotFound, false, false},
		{http.StatusInternalServerError, false, true},
	}
	for _, c := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/instances/import-1" || r.Header.Get("Authorization") != "Bearer token" {
				t.Errorf("unexpected request %s %q", r.URL.Path, r.Header.Get("Authorization"))
			}
			w.WriteHeader(c.status)
		}))
		hasAccess, err := NewImportDeployApi(server.URL).UserHasImportAccess("import-1", "Bearer token")
		server.Close()
		if hasAccess != c.hasAccess || (err != nil) != c.wantErr {
			t.Errorf("status %d: got %v, %v", c.status, hasAccess, err)
		}
	}
}

// Before SNRGY-3440 the status of a missing response was read first, which panicked.
func TestUserHasImportAccessUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	hasAccess, err := NewImportDeployApi(url).UserHasImportAccess("import-1", "Bearer token")
	if hasAccess || err == nil {
		t.Errorf("got %v, %v", hasAccess, err)
	}
}
