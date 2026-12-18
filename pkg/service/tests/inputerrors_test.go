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

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	pipelineLib "github.com/SENERGY-Platform/analytics-pipeline/lib"
	"github.com/SENERGY-Platform/analytics-serving/lib"
	"github.com/SENERGY-Platform/analytics-serving/pkg/api"
	"github.com/SENERGY-Platform/analytics-serving/pkg/config"
	"github.com/SENERGY-Platform/analytics-serving/pkg/db"
	"github.com/SENERGY-Platform/analytics-serving/pkg/service"
	"github.com/SENERGY-Platform/analytics-serving/pkg/service/tests/mocks"
	"github.com/SENERGY-Platform/permissions-v2/pkg/client"
	"github.com/SENERGY-Platform/permissions-v2/pkg/model"
	"github.com/google/uuid"
)

// countingDriver counts CreateInstance and DeleteInstance calls, so a test can show that a rejected request never
// reached the export worker.
type countingDriver struct {
	mocks.Driver
	created atomic.Int64
	deleted atomic.Int64
}

// nameFailingOnStore makes countingDriver return a service id longer than its varchar(255) column, so that storing the
// export fails after the driver succeeded; a failing driver would cost the 20 s of the create retries.
const nameFailingOnStore = "failing on store"

func (d *countingDriver) CreateInstance(instance *lib.Instance, dataFields string, tagFields string) (string, error) {
	d.created.Add(1)
	if instance.Name == nameFailingOnStore {
		return strings.Repeat("x", 256), nil
	}
	return d.Driver.CreateInstance(instance, dataFields, tagFields)
}

func (d *countingDriver) DeleteInstance(instance *lib.Instance) error {
	d.deleted.Add(1)
	return d.Driver.DeleteInstance(instance)
}

// pipelineStub grants every pipeline except "denied" (no access) and "broken" (the check itself fails). Ids starting
// with "operator" name no pipeline; every pipeline has the operator "operator".
type pipelineStub struct{}

func (pipelineStub) UserHasPipelineAccess(id string, _ string) (bool, error) {
	switch {
	case id == "denied", strings.HasPrefix(id, "operator"):
		return false, nil
	case id == "broken":
		return false, errors.New("pipeline registry unavailable")
	}
	return true, nil
}

func (p pipelineStub) GetPipeline(id string, token string) (pipelineLib.Pipeline, bool, error) {
	hasAccess, err := p.UserHasPipelineAccess(id, token)
	if !hasAccess {
		return pipelineLib.Pipeline{}, false, err
	}
	return pipelineLib.Pipeline{Id: id, Operators: []pipelineLib.Operator{{Id: "operator"}}}, true, nil
}

const messageSourceAccessDenied = "no access to the source of the export"

func TestCallerErrorsOnCreateAndUpdate(t *testing.T) {
	wg := &sync.WaitGroup{}
	defer wg.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := startPostgres(t, ctx, wg)
	if err := db.Init(&cfg); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.NewMigration(db.GetDB(), "").Migrate(); err != nil {
		t.Fatal(err)
	}

	permV2, err := client.NewTestClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err, _ = permV2.SetTopic(client.InternalAdminToken, client.Topic{Id: service.PermV2DeviceTopic})
	if err != nil {
		t.Fatal(err)
	}
	for device, owner := range map[string]string{"device1": TestTokenUser, "device2": SecendOwnerTokenUser} {
		_, err, _ = permV2.SetPermission(client.InternalAdminToken, service.PermV2DeviceTopic, device, client.ResourcePermissions{
			UserPermissions:  map[string]model.PermissionsMap{owner: {Read: true, Write: true, Execute: true, Administrate: true}},
			GroupPermissions: map[string]model.PermissionsMap{},
			RolePermissions:  map[string]model.PermissionsMap{},
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	driver := &countingDriver{}
	var (
		drv      service.Driver              = driver
		pipeline service.PipelineApiService  = pipelineStub{}
		imports  service.ImportDeployService = mocks.Imports{}
		perm     client.Client               = permV2
		influx   service.Influx              = mocks.Influx{}
	)
	newServer := func(t *testing.T, swappedFilterIdHandling string) *httptest.Server {
		t.Helper()
		router, err := api.CreateServer(&config.Config{Driver: "mock", CleanupConfig: config.CleanupConfig{WaitDuration: "1s"}, SwappedFilterIdHandling: swappedFilterIdHandling},
			&drv, &pipeline, &imports, &perm, &influx)
		if err != nil {
			t.Fatal(err)
		}
		return httptest.NewServer(router)
	}
	server := newServer(t, config.SwappedFilterIdReject)
	defer server.Close()
	// correctingServer shares the database with server, but corrects swapped operator filters.
	correctingServer := newServer(t, config.SwappedFilterIdCorrect)
	defer correctingServer.Close()

	sendTo := func(t *testing.T, server *httptest.Server, method string, path string, token string, body any) (int, []byte) {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, raw
	}
	send := func(t *testing.T, method string, path string, token string, body any) (int, []byte) {
		t.Helper()
		return sendTo(t, server, method, path, token, body)
	}

	createDatabase := func(t *testing.T, token string, dbType string, public bool) lib.ExportDatabase {
		t.Helper()
		status, raw := send(t, http.MethodPost, "/databases", token, lib.ExportDatabaseRequest{
			Name: dbType, Type: dbType, Deployment: "internal", Url: "?", EwFilterTopic: "?", Public: public,
		})
		if status != http.StatusOK {
			t.Fatalf("create database: status %d, body %s", status, raw)
		}
		var database lib.ExportDatabase
		if err := json.Unmarshal(raw, &database); err != nil {
			t.Fatal(err)
		}
		return database
	}
	influxDatabase := createDatabase(t, TestToken, "influxdb", false)
	timescaleDatabase := createDatabase(t, TestToken, "timescaledb", false)
	foreignDatabase := createDatabase(t, SecondOwnerToken, "influxdb", false)

	validRequest := func() lib.ServingRequest {
		return lib.ServingRequest{
			FilterType:       "deviceId",
			Filter:           "device1",
			Name:             "export",
			EntityName:       "entity",
			ServiceName:      "service",
			Topic:            "topic",
			Offset:           "largest",
			ExportDatabaseID: influxDatabase.ID,
		}
	}

	// state is the number of stored instances, permission resources of instances and export worker creates and deletes.
	type state struct{ instances, permissions, created, deleted int64 }
	current := func(t *testing.T) state {
		t.Helper()
		var instances int64
		if errs := db.DB.Model(&lib.Instance{}).Count(&instances).GetErrors(); len(errs) > 0 {
			t.Fatal(errs)
		}
		ids, err, _ := permV2.AdminListResourceIds(client.InternalAdminToken, service.ExportInstancePermissionsTopic, client.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return state{instances: instances, permissions: int64(len(ids)), created: driver.created.Load(), deleted: driver.deleted.Load()}
	}
	assertUnchanged := func(t *testing.T, before state) {
		t.Helper()
		if after := current(t); after != before {
			t.Errorf("state changed from %+v to %+v, want nothing created or deleted", before, after)
		}
	}

	validationErrors := func(t *testing.T, status int, raw []byte) map[string][]string {
		t.Helper()
		if status != http.StatusBadRequest {
			t.Fatalf("status %d, body %s, want 400", status, raw)
		}
		var body map[string]map[string][]string
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("body %s: %v", raw, err)
		}
		return body["validationErrors"]
	}
	assertFields := func(t *testing.T, errs map[string][]string, want ...string) {
		t.Helper()
		if len(errs) != len(want) {
			t.Errorf("validation errors %v, want exactly the fields %v", errs, want)
		}
		for _, field := range want {
			if len(errs[field]) == 0 {
				t.Errorf("validation errors %v, want an entry for %s", errs, field)
			}
		}
	}
	assertForbidden := func(t *testing.T, status int, raw []byte) {
		t.Helper()
		if status != http.StatusForbidden || string(raw) != messageSourceAccessDenied {
			t.Errorf("status %d, body %q, want 403 %q", status, raw, messageSourceAccessDenied)
		}
	}
	create := func(t *testing.T, request lib.ServingRequest) (int, []byte) {
		t.Helper()
		return send(t, http.MethodPost, "/instance", TestToken, request)
	}

	t.Run("unknown filter type", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.FilterType = "foo"
		status, raw := create(t, request)
		assertFields(t, validationErrors(t, status, raw), "FilterType")
		assertUnchanged(t, before)
	})

	t.Run("description at the column limit", func(t *testing.T) {
		request := validRequest()
		request.Description = strings.Repeat("ä", 255)
		status, raw := create(t, request)
		if status != http.StatusCreated {
			t.Fatalf("status %d, body %s, want 201", status, raw)
		}
		var instance lib.Instance
		if err := json.Unmarshal(raw, &instance); err != nil {
			t.Fatal(err)
		}
		var stored lib.Instance
		if errs := db.DB.Where("id = ?", instance.ID.String()).First(&stored).GetErrors(); len(errs) > 0 {
			t.Fatal(errs)
		}
		if stored.Description != request.Description {
			t.Errorf("stored description has %d characters, want the 255 sent", len([]rune(stored.Description)))
		}
	})

	t.Run("description beyond the column limit", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.Description = strings.Repeat("ä", 256)
		status, raw := create(t, request)
		assertFields(t, validationErrors(t, status, raw), "Description")
		assertUnchanged(t, before)
	})

	t.Run("value name beyond the column limit", func(t *testing.T) {
		request := validRequest()
		request.Values = []lib.ServingRequestValue{{Name: "a", Type: "float", Path: "a"}, {Name: strings.Repeat("x", 256), Type: "float", Path: "b"}}
		status, raw := create(t, request)
		assertFields(t, validationErrors(t, status, raw), "Values[1].Name")
	})

	t.Run("device of another user", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.Filter = "device2"
		status, raw := create(t, request)
		assertForbidden(t, status, raw)
		assertUnchanged(t, before)
	})

	t.Run("unknown device", func(t *testing.T) {
		request := validRequest()
		request.Filter = uuid.NewString()
		status, raw := create(t, request)
		assertForbidden(t, status, raw)
	})

	t.Run("pipeline without access", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "denied:operator"
		status, raw := create(t, request)
		assertForbidden(t, status, raw)
		assertUnchanged(t, before)
	})

	t.Run("failing pipeline check stays a server error", func(t *testing.T) {
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "broken:operator"
		status, raw := create(t, request)
		// SNRGY-3440: the caller reads what failed, not the answer of the pipeline registry
		if status != http.StatusInternalServerError || string(raw) != "could not check the access to the pipeline broken" {
			t.Errorf("status %d, body %q, want 500 naming the failed check", status, raw)
		}
	})

	// SNRGY-2174: before, a filter without the operator part passed the check and made the export worker panic.
	t.Run("operator filter without operator id", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "pipeline"
		status, raw := create(t, request)
		assertFields(t, validationErrors(t, status, raw), "Filter")
		assertUnchanged(t, before)
	})

	// SNRGY-2174: the probe for swapped parts only explains a denial; when it fails, the denial stands.
	t.Run("failing swap probe keeps the denial", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "denied:broken"
		status, raw := create(t, request)
		assertForbidden(t, status, raw)
		assertUnchanged(t, before)
	})

	t.Run("swapped operator filter is rejected", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "operator:pipeline"
		status, raw := create(t, request)
		errs := validationErrors(t, status, raw)
		assertFields(t, errs, "Filter")
		want := `Filter "operator:pipeline" looks like "<operator id>:<pipeline id>"; this field expects "<pipeline id>:<operator id>"`
		if len(errs["Filter"]) != 1 || errs["Filter"][0] != want {
			t.Errorf("validation errors %v, want %q", errs, want)
		}
		assertUnchanged(t, before)
	})

	t.Run("swapped operator filter is stored corrected", func(t *testing.T) {
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "operator:pipeline"
		status, raw := sendTo(t, correctingServer, http.MethodPost, "/instance", TestToken, request)
		if status != http.StatusCreated {
			t.Fatalf("status %d, body %s, want 201", status, raw)
		}
		var instance lib.Instance
		if err := json.Unmarshal(raw, &instance); err != nil {
			t.Fatal(err)
		}
		var stored lib.Instance
		if errs := db.DB.Where("id = ?", instance.ID.String()).First(&stored).GetErrors(); len(errs) > 0 {
			t.Fatal(errs)
		}
		if instance.Filter != "pipeline:operator" || stored.Filter != "pipeline:operator" {
			t.Errorf("answered filter %q, stored filter %q, want the corrected pipeline:operator", instance.Filter, stored.Filter)
		}
	})

	t.Run("create that fails to store the export", func(t *testing.T) {
		request := validRequest()
		request.Name = nameFailingOnStore
		status, raw := create(t, request)
		if status != http.StatusInternalServerError || string(raw) != "could not store the export" {
			t.Errorf("status %d, body %q, want 500 naming the failed step without the database error", status, raw)
		}
	})

	t.Run("timescale database without timestamp format", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.ExportDatabaseID, request.TimePath = timescaleDatabase.ID, "time"
		status, raw := create(t, request)
		assertFields(t, validationErrors(t, status, raw), "TimestampFormat")
		assertUnchanged(t, before)
	})

	t.Run("timescale database without time path and timestamp format", func(t *testing.T) {
		before := current(t)
		request := validRequest()
		request.ExportDatabaseID = timescaleDatabase.ID
		status, raw := create(t, request)
		assertFields(t, validationErrors(t, status, raw), "TimePath", "TimestampFormat")
		assertUnchanged(t, before)
	})

	t.Run("timescale database with time path and timestamp format", func(t *testing.T) {
		request := validRequest()
		request.ExportDatabaseID, request.TimePath, request.TimestampFormat = timescaleDatabase.ID, "time", "unix"
		if status, raw := create(t, request); status != http.StatusCreated {
			t.Errorf("status %d, body %s, want 201", status, raw)
		}
	})

	for name, databaseId := range map[string]string{
		"unknown export database":                 uuid.NewString(),
		"private export database of another user": foreignDatabase.ID,
		"missing export database":                 "",
	} {
		t.Run(name, func(t *testing.T) {
			before := current(t)
			request := validRequest()
			request.ExportDatabaseID = databaseId
			status, raw := create(t, request)
			assertFields(t, validationErrors(t, status, raw), "ExportDatabaseID")
			assertUnchanged(t, before)
		})
	}

	createdInstance := func(t *testing.T, request lib.ServingRequest) lib.Instance {
		t.Helper()
		status, raw := create(t, request)
		if status != http.StatusCreated {
			t.Fatalf("status %d, body %s, want 201", status, raw)
		}
		var instance lib.Instance
		if err := json.Unmarshal(raw, &instance); err != nil {
			t.Fatal(err)
		}
		return instance
	}
	stored := func(t *testing.T, id string) lib.Instance {
		t.Helper()
		var instance lib.Instance
		if errs := db.DB.Where("id = ?", id).Preload("Values").Preload("ExportDatabase").First(&instance).GetErrors(); len(errs) > 0 {
			t.Fatal(errs)
		}
		return instance
	}
	update := func(t *testing.T, id string, request lib.ServingRequest) (int, []byte) {
		t.Helper()
		return send(t, http.MethodPut, "/instance/"+id, TestToken, request)
	}
	// assertStoredUnchanged compares the JSON form, since reflect.DeepEqual would also compare the time zone pointers.
	assertStoredUnchanged := func(t *testing.T, before lib.Instance) {
		t.Helper()
		after := stored(t, before.ID.String())
		wantJson, err := json.Marshal(before)
		if err != nil {
			t.Fatal(err)
		}
		gotJson, err := json.Marshal(after)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotJson, wantJson) {
			t.Errorf("stored export changed from %s to %s", wantJson, gotJson)
		}
	}

	t.Run("update to a timescale database without timestamp format", func(t *testing.T) {
		request := validRequest()
		request.ExportDatabaseID, request.TimePath, request.TimestampFormat = timescaleDatabase.ID, "time", "unix"
		instance := createdInstance(t, request)
		before, beforeState := stored(t, instance.ID.String()), current(t)
		request.TimestampFormat = ""
		status, raw := update(t, instance.ID.String(), request)
		assertFields(t, validationErrors(t, status, raw), "TimestampFormat")
		assertUnchanged(t, beforeState)
		assertStoredUnchanged(t, before)
	})

	t.Run("update to an unknown export database", func(t *testing.T) {
		instance := createdInstance(t, validRequest())
		before, beforeState := stored(t, instance.ID.String()), current(t)
		request := validRequest()
		request.ExportDatabaseID = uuid.NewString()
		status, raw := update(t, instance.ID.String(), request)
		assertFields(t, validationErrors(t, status, raw), "ExportDatabaseID")
		assertUnchanged(t, beforeState)
		assertStoredUnchanged(t, before)
	})

	t.Run("update that fails to recreate the export", func(t *testing.T) {
		instance := createdInstance(t, validRequest())
		request := validRequest()
		request.Name = nameFailingOnStore
		status, raw := update(t, instance.ID.String(), request)
		if status != http.StatusInternalServerError || string(raw) != "could not start the export again after the update, the previous export is removed" {
			t.Errorf("status %d, body %q, want 500 naming the failed step", status, raw)
		}
	})

	t.Run("valid update", func(t *testing.T) {
		instance := createdInstance(t, validRequest())
		beforeState := current(t)
		request := validRequest()
		request.Name, request.ExportDatabaseID, request.TimePath, request.TimestampFormat = "renamed", timescaleDatabase.ID, "time", "unix"
		status, raw := update(t, instance.ID.String(), request)
		if status != http.StatusOK {
			t.Fatalf("status %d, body %s, want 200", status, raw)
		}
		after := stored(t, instance.ID.String())
		if after.Name != "renamed" || after.ExportDatabaseID != timescaleDatabase.ID || after.TimestampFormat != "unix" {
			t.Errorf("stored export %+v, want the name, database and timestamp format of the update", after)
		}
		want := beforeState
		want.created++
		want.deleted++
		if got := current(t); got != want {
			t.Errorf("state %+v, want %+v: one delete and one create", got, want)
		}
	})

	t.Run("update with a swapped operator filter is stored corrected", func(t *testing.T) {
		instance := createdInstance(t, validRequest())
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "operator:pipeline"
		status, raw := sendTo(t, correctingServer, http.MethodPut, "/instance/"+instance.ID.String(), TestToken, request)
		if status != http.StatusOK {
			t.Fatalf("status %d, body %s, want 200", status, raw)
		}
		if after := stored(t, instance.ID.String()); after.FilterType != "operatorId" || after.Filter != "pipeline:operator" {
			t.Errorf("stored filter %s %q, want operatorId with the corrected pipeline:operator", after.FilterType, after.Filter)
		}
	})

	// A filter with more than two parts was accepted before SNRGY-2174; an export holding one must stay updatable.
	t.Run("update of an operator filter with more than two parts", func(t *testing.T) {
		request := validRequest()
		request.FilterType, request.Filter = "operatorId", "pipeline:operator:x"
		instance := createdInstance(t, request)
		request.Name = "renamed"
		status, raw := update(t, instance.ID.String(), request)
		if status != http.StatusOK {
			t.Fatalf("status %d, body %s, want 200", status, raw)
		}
		if after := stored(t, instance.ID.String()); after.Filter != "pipeline:operator:x" || after.Name != "renamed" {
			t.Errorf("stored export %q %q, want the unchanged filter and the new name", after.Filter, after.Name)
		}
	})

	t.Run("update to a device of another user", func(t *testing.T) {
		status, raw := create(t, validRequest())
		if status != http.StatusCreated {
			t.Fatalf("status %d, body %s, want 201", status, raw)
		}
		var instance lib.Instance
		if err := json.Unmarshal(raw, &instance); err != nil {
			t.Fatal(err)
		}
		before := current(t)
		request := validRequest()
		request.Filter = "device2"
		status, raw = send(t, http.MethodPut, "/instance/"+instance.ID.String(), TestToken, request)
		assertForbidden(t, status, raw)
		assertUnchanged(t, before)
		var stored lib.Instance
		if errs := db.DB.Where("id = ?", instance.ID.String()).First(&stored).GetErrors(); len(errs) > 0 {
			t.Fatal(errs)
		}
		if stored.Filter != "device1" {
			t.Errorf("stored filter = %q, want the unchanged device1", stored.Filter)
		}
	})
}
