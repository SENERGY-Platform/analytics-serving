/*
 * Copyright 2025 InfAI (CC SES)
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
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SENERGY-Platform/analytics-serving/lib"
	"github.com/SENERGY-Platform/analytics-serving/pkg/config"
	"github.com/SENERGY-Platform/analytics-serving/pkg/db"
	"github.com/SENERGY-Platform/analytics-serving/pkg/util"
	permV2Client "github.com/SENERGY-Platform/permissions-v2/pkg/client"
	"github.com/google/uuid"
	_ "github.com/influxdata/influxdb1-client"
	"github.com/jinzhu/gorm"
	"github.com/robfig/cron/v3"
)

type Serving struct {
	driver                 Driver
	influx                 Influx
	pipelineService        PipelineApiService
	importDeployService    ImportDeployService
	exportDatabaseIdPrefix string
	permissionsV2          permV2Client.Client
	permMux                sync.RWMutex
	// swappedFilterIdHandling is config.SwappedFilterIdReject or config.SwappedFilterIdCorrect.
	swappedFilterIdHandling string
}

func NewServing(driver Driver,
	influx Influx,
	pipelineService PipelineApiService,
	importDeployService ImportDeployService,
	exportDatabaseIdPrefix string,
	permissionsV2 permV2Client.Client,
	cleanupChron string,
	cleanupRecheckWait time.Duration,
	swappedFilterIdHandling string) (*Serving, error) {
	switch swappedFilterIdHandling {
	case config.SwappedFilterIdReject, config.SwappedFilterIdCorrect:
	default:
		return nil, fmt.Errorf("unknown swapped filter id handling %q", swappedFilterIdHandling)
	}
	if permissionsV2 != nil {
		_, err, _ := permissionsV2.SetTopic(permV2Client.InternalAdminToken, permV2Client.Topic{
			Id: ExportInstancePermissionsTopic,
		})
		if err != nil {
			return nil, err
		}
	}
	result := &Serving{
		driver:                  driver,
		influx:                  influx,
		pipelineService:         pipelineService,
		importDeployService:     importDeployService,
		exportDatabaseIdPrefix:  exportDatabaseIdPrefix,
		permissionsV2:           permissionsV2,
		swappedFilterIdHandling: swappedFilterIdHandling,
	}
	err := result.ExportInstanceCleanup(cleanupRecheckWait)
	if err != nil {
		return nil, err
	}
	if cleanupChron != "" && cleanupChron != "-" {
		runner := cron.New()
		_, err = runner.AddFunc(cleanupChron, func() {
			err = result.ExportInstanceCleanup(cleanupRecheckWait)
			if err != nil {
				util.Logger.Error("cleanup fail", "error", err)
			}
		})
		if err != nil {
			return nil, err
		}
		runner.Start()
	}
	return result, nil
}

func (f *Serving) CreateInstance(req lib.ServingRequest, userId string, token string) (instance lib.Instance, err error) {
	access, err := f.userHasSourceAccess(&req, token)
	if !access {
		return
	}
	// Checked before the permission is written, so that a request error leaves nothing to clean up.
	database, err := f.exportDatabaseForRequest(req, userId)
	if err != nil {
		return
	}
	id := uuid.New()
	appId := uuid.New()

	if f.permissionsV2 != nil {
		f.permMux.RLock()
		defer f.permMux.RUnlock()
		_, err, _ = f.permissionsV2.SetPermission(
			permV2Client.InternalAdminToken,
			ExportInstancePermissionsTopic,
			id.String(),
			permV2Client.ResourcePermissions{
				UserPermissions:  map[string]permV2Client.PermissionsMap{userId: {Read: true, Write: true, Execute: true, Administrate: true}},
				GroupPermissions: map[string]permV2Client.PermissionsMap{},
				RolePermissions:  map[string]permV2Client.PermissionsMap{},
			})
		if err != nil {
			return instance, &FailedStep{Step: "could not set the permissions of the export", Cause: err}
		}
	}

	instance, err = f.createInstanceForDatabase(id, appId, req, userId, database)
	if err != nil {
		if f.permissionsV2 != nil {
			temperr, _ := f.permissionsV2.RemoveResource(permV2Client.InternalAdminToken, ExportInstancePermissionsTopic, id.String())
			util.Logger.Error("remove inconsistent permission", "error", err, "temperr", temperr)
		}
		return instance, err
	}
	return
}

// exportDatabaseForRequest loads the export database of a created or updated export and checks the fields its type requires.
func (f *Serving) exportDatabaseForRequest(req lib.ServingRequest, userId string) (database lib.ExportDatabase, err error) {
	database, errs := f.GetExportDatabase(req.ExportDatabaseID, userId)
	if len(errs) > 0 {
		for _, e := range errs {
			if gorm.IsRecordNotFoundError(e) {
				return database, &InputError{Field: "ExportDatabaseID", Message: "The field 'ExportDatabaseID' must name an export database the user can access"}
			}
		}
		return database, &FailedStep{Step: "could not load the export database", Cause: errors.Join(errs...)}
	}
	if database.Type == exportDatabaseTypeTimescaleDB {
		var missing []error
		if req.TimePath == "" {
			missing = append(missing, &InputError{Field: "TimePath", Message: "The field 'TimePath' is required for a TimescaleDB export database"})
		}
		if req.TimestampFormat == "" {
			missing = append(missing, &InputError{Field: "TimestampFormat", Message: "The field 'TimestampFormat' is required for a TimescaleDB export database"})
		}
		err = errors.Join(missing...)
	}
	return
}

func (f *Serving) createInstanceForDatabase(id uuid.UUID, appId uuid.UUID, req lib.ServingRequest, userId string, database lib.ExportDatabase) (instance lib.Instance, err error) {
	instance, dataFields, tagFields := populateInstance(id, appId, req, userId)
	instance.ExportDatabase = database
	err = util.Retry(5, 5*time.Second, func() (err error) {
		serviceId, err := f.driver.CreateInstance(&instance, dataFields, tagFields)
		if err == nil {
			instance.RancherServiceId = serviceId
		}
		return
	})
	if err != nil {
		return instance, &FailedStep{Step: "could not start the export", Cause: err}
	} else {
		db.DB.NewRecord(instance)
		errs := db.DB.Create(&instance).GetErrors()
		if len(errs) > 0 {
			err2 := util.Retry(5, 5*time.Second, func() (e error) {
				e = f.driver.DeleteInstance(&instance)
				return
			})
			if err2 != nil {
				errs = append(errs, err2)
			}
			err = &FailedStep{Step: "could not store the export", Cause: errors.New("serving - creating export failed - " + fmt.Sprint(errs))}
			return
		}
		util.Logger.Debug("serving - successfully created export - " + instance.ID.String())
	}
	return
}

func (f *Serving) UpdateInstance(id string, userId string, request lib.ServingRequest, token string) (instance lib.Instance, errors []error) {
	access, err := f.userHasSourceAccess(&request, token)
	if !access {
		errors = append(errors, err)
		return
	}
	query := db.DB.Where("id = ? AND user_id = ?", id, userId)
	if f.permissionsV2 != nil {
		access, err, _ = f.permissionsV2.CheckPermission(token, ExportInstancePermissionsTopic, id, permV2Client.Write)
		if err != nil {
			return instance, []error{&FailedStep{Step: "could not check the permissions of the export", Cause: err}}
		}
		if !access {
			return instance, []error{fmt.Errorf("access denied: %w", ErrExportAccessDenied)}
		}
		query = db.DB.Where("id = ?", id)
	}
	errors = query.Preload("Values").Preload("ExportDatabase").First(&instance).GetErrors()
	if len(errors) > 0 {
		return instance, []error{&FailedStep{Step: "could not load the export", Cause: joinErrors(errors)}}
	}
	// Checked before the export is deleted, so that a request error leaves it in place.
	database, err := f.exportDatabaseForRequest(request, userId)
	if err != nil {
		return instance, []error{err}
	}
	uid, _ := uuid.Parse(id)
	appId := instance.ApplicationId
	if appId.ID() == 0 {
		appId = uuid.New()
	}
	if request.Offset != instance.Offset {
		appId = uuid.New()
	}
	requestInstance, _, _ := populateInstance(uid, appId, request, userId)
	requestInstance.RancherServiceId = instance.RancherServiceId
	requestInstance.CreatedAt = instance.CreatedAt
	instance, err = f.update(id, userId, request, requestInstance, uid, appId, database)
	if err != nil {
		errors = append(errors, err)
	}
	return
}

// update deletes the export and creates it anew. A failure after the delete loses the export; it is reported, not undone.
func (f *Serving) update(id string, userId string, request lib.ServingRequest, instance lib.Instance, uid uuid.UUID, appId uuid.UUID, database lib.ExportDatabase) (lib.Instance, error) {
	err := util.Retry(5, 5*time.Second, func() (err error) {
		//we use an empty userId to indicate that the user should not be checked
		//the check has already been done by UpdateInstance()
		_, errs := f.deleteInstance(id, "")
		if len(errs) > 0 {
			err = errs[0]
		}
		return err
	})
	if err != nil {
		return instance, &FailedStep{Step: "could not stop the export for the update", Cause: err}
	}
	instance, err = f.createInstanceForDatabase(uid, appId, request, userId, database)
	if err != nil {
		return instance, &FailedStep{Step: "could not start the export again after the update, the previous export is removed", Cause: err}
	}
	util.Logger.Debug("serving - successfully updated export - " + instance.ID.String())
	return instance, nil
}

func (f *Serving) GetInstance(id string, userId string, token string, admin bool) (instance lib.Instance, errors []error) {
	var query *gorm.DB
	DB := db.DB
	if admin {
		query = DB.Where("id = ?", id)
	} else if f.permissionsV2 != nil {
		access, err, _ := f.permissionsV2.CheckPermission(token, ExportInstancePermissionsTopic, id, permV2Client.Read)
		if err != nil {
			return instance, []error{err}
		}
		if !access {
			return instance, []error{fmt.Errorf("access denied")}
		}
		query = DB.Where("id = ?", id)
	} else {
		query = DB.Where("id = ? AND user_id = ?", id, userId)
	}
	errors = query.Preload("Values").Preload("ExportDatabase").First(&instance).GetErrors()
	return
}

func (f *Serving) getInstanceById(id string) (instance lib.Instance, err error) {
	query := db.DB.Where("id = ?", id)
	err = errors.Join(query.Preload("Values").Preload("ExportDatabase").First(&instance).GetErrors()...)
	return
}

func (f *Serving) GetInstancesForUser(userId string, args map[string][]string, token string) (instances lib.Instances, count int64, errors []error) {
	return f.GetInstances(userId, args, false, token)
}

func (f *Serving) GetInstances(userId string, args map[string][]string, admin bool, token string) (instances lib.Instances, total int64, errors []error) {
	order, hasOrder, err := parseOrderArg(args, instanceOrderColumns)
	if err != nil {
		return instances, total, []error{err}
	}
	DB := db.DB
	tx := DB.Select("*")
	countTx := DB
	if !admin {
		tx = DB.Select("*").Where("user_id = ?", userId)
		countTx = DB.Where("user_id = ?", userId)
		if f.permissionsV2 != nil {
			ids, err, _ := f.permissionsV2.ListAccessibleResourceIds(token, ExportInstancePermissionsTopic, permV2Client.ListOptions{}, permV2Client.Read)
			if err != nil {
				return instances, total, []error{err}
			}
			if len(ids) == 0 {
				return lib.Instances{}, 0, nil
			}
			tx = DB.Select("*").Where("id IN (?)", ids)
			countTx = DB.Where("id IN (?)", ids)
		}
	}
	for arg, value := range args {
		if arg == "limit" {
			tx = tx.Limit(value[0])
		}
		if arg == "offset" {
			tx = tx.Offset(value[0])
		}
		if arg == "search" {
			search := strings.SplitN(value[0], ":", 2)
			if len(search) > 1 {
				allowed := []string{"name", "description", "entity_name", "service_name"}
				if util.StringInSlice(search[0], allowed) {
					tx = tx.Where(search[0]+" ILIKE ?", "%"+search[1]+"%")
					countTx = countTx.Where(search[0]+" ILIKE ?", "%"+search[1]+"%")
				}
			} else {
				tx = tx.Where("name ILIKE ?", "%"+value[0]+"%")
				countTx = countTx.Where("name ILIKE ?", "%"+value[0]+"%")
			}

		}
		if arg == "generated" {
			if value[0] == "true" {
				tx = tx.Where("generated = TRUE")
				countTx = countTx.Where("generated = TRUE")
			} else {
				tx = tx.Where("generated = FALSE")
				countTx = countTx.Where("generated = FALSE")
			}
		}
		if arg == "export_database_id" {
			tx = tx.Where("export_database_id = ?", value[0])
			countTx = countTx.Where("export_database_id = ?", value[0])
		}
		if arg == "internal_only" {
			if value[0] == "true" {
				tx = tx.Where("export_database_id IN (?)", DB.Table("export_databases").Select("id").Where("deployment = ? AND (public = TRUE OR user_id = ?)", "internal", userId).SubQuery())
				countTx = countTx.Where("export_database_id IN (?)", DB.Table("export_databases").Select("id").Where("deployment = ? AND (public = TRUE OR user_id = ?)", "internal", userId).SubQuery())
			}
		}
	}
	for _, o := range pageOrder(args, order, hasOrder) {
		tx = tx.Order(o.clause(DB))
	}
	errors = tx.Preload("Values").Preload("ExportDatabase").Find(&instances).GetErrors()
	countTx.Find(&lib.Instances{}).Count(&total)
	return
}

// DeleteInstancesForUser deletes the given instances concurrently and reports deleted ids and errors in input order.
// It must not hold permMux while waiting: every delete takes the read lock itself, and a pending writer would block them.
func (f *Serving) DeleteInstancesForUser(ids []string, userId string, token string) (deleted []string, errors []error) {
	// Duplicates are dropped so that no instance is deleted by two goroutines at once.
	ids = uniqueInOrder(ids)
	type result struct {
		success bool
		errs    []error
	}
	results := make([]result, len(ids))
	forEachParallel(len(ids), maxParallelDeletes, func(i int) {
		success, errs := f.DeleteInstanceWithPermHandling(ids[i], userId, false, token)
		results[i] = result{success: success, errs: errs}
	})
	for i, r := range results {
		if r.success {
			deleted = append(deleted, ids[i])
		} else {
			errors = append(errors, r.errs...)
		}
	}
	return
}

func (f *Serving) DeleteInstanceForUser(id string, userId string, token string) (deleted bool, errors []error) {
	return f.DeleteInstanceWithPermHandling(id, userId, false, token)
}

func (f *Serving) DeleteInstanceWithPermHandling(id string, userId string, admin bool, token string) (deleted bool, errors []error) {
	if f.permissionsV2 != nil {
		f.permMux.RLock()
		defer f.permMux.RUnlock()
	}
	if admin {
		userId = ""
	}
	if f.permissionsV2 != nil && !admin {
		userId = ""
		//use CheckMultiplePermissions with accessMap to allow deletion of unknown resources
		accessMap, err, _ := f.permissionsV2.CheckMultiplePermissions(token, ExportInstancePermissionsTopic, []string{id}, permV2Client.Administrate)
		if err != nil {
			return deleted, []error{err}
		}
		access, exists := accessMap[id]
		if !exists {
			util.Logger.Warn("unable to find export instance in permissions-v2 "+id, "id", id)
			return false, nil
		}
		if !access {
			return false, []error{fmt.Errorf("access denied")}
		}
	}
	deleted, errors = f.deleteInstance(id, userId)
	if len(errors) > 0 {
		return deleted, errors
	}
	if f.permissionsV2 != nil && deleted {
		err := util.Retry(5, 5*time.Second, func() (err error) {
			err, _ = f.permissionsV2.RemoveResource(permV2Client.InternalAdminToken, ExportInstancePermissionsTopic, id)
			return
		})
		if err != nil {
			return deleted, []error{err}
		}
	}
	return
}

func (f *Serving) deleteInstance(id string, userId string) (deleted bool, errors []error) {
	tx := db.DB.Where("id = ?", id)
	if userId != "" {
		tx = db.DB.Where("id = ? AND user_id = ?", id, userId)
	}
	deleted = false
	instance := lib.Instance{}

	errors = tx.Preload("ExportDatabase").First(&instance).GetErrors()
	if len(errors) > 0 {
		for _, e := range errors {
			if gorm.IsRecordNotFoundError(e) {
				errors = nil
				return
			}
		}
		return
	}
	err := util.Retry(5, 5*time.Second, func() (err error) {
		err = f.driver.DeleteInstance(&instance)
		return
	})
	if err != nil {
		errors = append(errors, err)
		return
	} else {
		deleted = true
		errors = db.DB.Delete(&instance).GetErrors()
		if instance.ExportDatabase.Type == "influxdb" {
			errs := f.influx.ForceDeleteMeasurement(id, userId, instance)
			if len(errs) > 0 {
				for _, e := range errs {
					errors = append(errors, e)
				}
			}
		}
	}
	return deleted, errors
}

func (f *Serving) CreateFromInstance(instance *lib.Instance) (err error) {
	var servingRequestValues []lib.ServingRequestValue
	for _, value := range instance.Values {
		servingRequestValues = append(servingRequestValues, lib.ServingRequestValue{
			Name: value.Name,
			Type: value.Type,
			Path: value.Path,
			Tag:  value.Tag,
		})
	}
	var dataFields, tagFields string
	_, dataFields, tagFields = transformServingValues(instance.ID, servingRequestValues)
	instance.RancherServiceId, err = f.driver.CreateInstance(instance, dataFields, tagFields)
	return
}

// userHasSourceAccess returns access == false only together with an error. A failed check stays a plain error, only
// a denial wraps ErrSourceAccessDenied.
// userHasSourceAccess checks that the user may read the source of an export. A denial wraps ErrSourceAccessDenied, a
// failure to ask the responsible service is a FailedStep, and an unknown filter type or a malformed or swapped
// operatorId filter an InputError. It may correct req.Filter, see operatorFilterAccess.
func (f *Serving) userHasSourceAccess(req *lib.ServingRequest, token string) (access bool, err error) {
	access = false
	switch req.FilterType {
	case "deviceId":
		hasAccess, e, code := f.permissionsV2.CheckPermission(token, PermV2DeviceTopic, req.Filter, permV2Client.Read)
		// permissions-v2 answers 403 or 404 for a device the user may not see
		if e != nil && code != http.StatusForbidden && code != http.StatusNotFound {
			return access, &FailedStep{Step: "could not check the access to the device " + req.Filter, Cause: e}
		}
		if e != nil || !hasAccess {
			return access, fmt.Errorf("serving - user does not have the rights to access the devices: %w", ErrSourceAccessDenied)
		}
	case "operatorId":
		if hasAccess, e := f.operatorFilterAccess(req, token); !hasAccess {
			return access, e
		}
	case "import_id":
		hasAccess, e := f.importDeployService.UserHasImportAccess(req.Filter, token)
		if e != nil {
			return access, &FailedStep{Step: "could not check the access to the import " + req.Filter, Cause: e}
		}
		if !hasAccess {
			return access, fmt.Errorf("serving - user does not have the rights to access the import: %w", ErrSourceAccessDenied)
		}
	default:
		return false, &InputError{Field: "FilterType", Message: "The field 'FilterType' must be one of: deviceId, operatorId, import_id"}
	}
	access = true
	return
}

func populateInstance(id uuid.UUID, appId uuid.UUID, req lib.ServingRequest, userId string) (instance lib.Instance, dataFields string, tagFields string) {
	instance = lib.Instance{
		ID:               id,
		Measurement:      id.String(),
		Name:             req.Name,
		ApplicationId:    appId,
		Description:      req.Description,
		EntityName:       req.EntityName,
		ServiceName:      req.ServiceName,
		Topic:            req.Topic,
		Filter:           req.Filter,
		FilterType:       req.FilterType,
		UserId:           userId,
		Database:         userId,
		TimePath:         req.TimePath,
		Offset:           req.Offset,
		Generated:        req.Generated,
		ExportDatabaseID: req.ExportDatabaseID,
		TimestampFormat:  req.TimestampFormat,
		TimestampUnique:  req.TimestampUnique,
	}
	if req.TimePrecision != "" {
		instance.TimePrecision = &req.TimePrecision
	}

	instance.Values, dataFields, tagFields = transformServingValues(id, req.Values)

	return
}

func transformServingValues(id uuid.UUID, requestValues []lib.ServingRequestValue) (values []lib.Value, dataFields string, tagFields string) {
	dataFields = "{"
	tagFields = "{"
	for _, value := range requestValues {
		values = append(values, lib.Value{InstanceID: id, Name: value.Name, Type: value.Type, Path: value.Path, Tag: value.Tag})
		if value.Tag {
			if len(tagFields) > 1 {
				tagFields = tagFields + ","
			}
			tagFields = tagFields + "\"" + value.Name + ":" + value.Type + "\":\"" + value.Path + "\""
		} else {
			if len(dataFields) > 1 {
				dataFields = dataFields + ","
			}
			dataFields = dataFields + "\"" + value.Name + ":" + value.Type + "\":\"" + value.Path + "\""
		}
	}
	dataFields = dataFields + "}"
	tagFields = tagFields + "}"
	return
}
