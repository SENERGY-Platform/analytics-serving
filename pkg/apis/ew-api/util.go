package ew_api

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/SENERGY-Platform/analytics-serving/pkg/service"
	"github.com/SENERGY-Platform/analytics-serving/pkg/util"
	permV2Client "github.com/SENERGY-Platform/permissions-v2/pkg/client"
	"github.com/segmentio/kafka-go"
)

const (
	TypeDevice = "deviceId"
	// TypeAnalytics filters by the output of an analytics operator. Its filter is <pipeline id>:<operator id>;
	// analytics-flow-engine writes the opposite order <operator id>:<pipeline id> in its pipeline request.
	TypeAnalytics    = "operatorId"
	TypeImport       = "import_id"
	MappingData      = ":data"
	MappingExtra     = ":extra"
	IdentKeyDevice   = "device_id"
	IdentKeyService  = "service_id"
	IdentKeyPipeline = "pipeline_id"
	IdentKeyOperator = "operator_id"
	IdentKeyImport   = "import_id"
	InfluxDB         = "influxdb"
	TimescaleDB      = "timescaledb"
)

func addIdentifier(identifiers *[]Identifier, key string, value string) {
	*identifiers = append(*identifiers, Identifier{
		Key:   key,
		Value: value,
	})
}

// genIdentifiers adds the identifiers the export worker matches messages against. For TypeAnalytics the first part
// of the filter becomes pipeline_id and the second operator_id, further parts are ignored; a filter in the wrong
// order matches no message. A filter with fewer than two parts is an error, since a stored export may predate the
// check of the request.
func genIdentifiers(identifiers *[]Identifier, filterType string, filter string, topic string) error {
	switch filterType {
	case TypeDevice:
		addIdentifier(identifiers, IdentKeyDevice, filter)
		addIdentifier(identifiers, IdentKeyService, strings.ReplaceAll(topic, "_", ":"))
	case TypeAnalytics:
		values := strings.Split(filter, ":")
		if len(values) < 2 {
			return fmt.Errorf("filter %q of type %s is not <pipeline id>:<operator id>", filter, filterType)
		}
		addIdentifier(identifiers, IdentKeyPipeline, values[0])
		addIdentifier(identifiers, IdentKeyOperator, values[1])
	case TypeImport:
		addIdentifier(identifiers, IdentKeyImport, filter)
	}
	return nil
}

func genFieldsMap(fieldsMap *map[string]string, fields *string) (err error) {
	err = json.Unmarshal([]byte(*fields), &fieldsMap)
	return
}

func addMappings(mappings map[string]string, fieldsMap map[string]string, mappingType string) {
	for key, val := range fieldsMap {
		dst := strings.Split(key, ":")
		mappings[dst[0]+mappingType] = val
	}
}

func shortenId(longId string) (string, error) {
	parts := strings.Split(longId, ":")
	noPrefix := parts[len(parts)-1]
	noPrefix = strings.ReplaceAll(noPrefix, "-", "")
	bytes, err := hex.DecodeString(noPrefix)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func checkTopic(partitions *[]kafka.Partition, topic string) bool {
	for _, p := range *partitions {
		if p.Topic == topic {
			return true
		}
	}
	return false
}

func publishInstances(serving *service.Serving, missingIds *[]string) (err error) {
	for _, id := range *missingIds {
		instances, _, errs := serving.GetInstances("", map[string][]string{"export_database_id": {id}}, true, permV2Client.InternalAdminToken)
		if len(errs) > 0 {
			util.Logger.Error("getting instances failed", "error", errs)
			err = errors.New("getting instances failed")
			return
		}
		if len(instances) > 0 {
			for _, instance := range instances {
				util.Logger.Debug("publishing instance '" + instance.ID.String() + "' to '" + instance.ExportDatabase.EwFilterTopic + "'")
				err = serving.CreateFromInstance(&instance)
				if err != nil {
					util.Logger.Error("failed to create from instance", "error", err)
				}
			}
		}
	}
	return
}

func stringInSlice(sl *[]string, s string) bool {
	for _, c := range *sl {
		if c == s {
			return true
		}
	}
	return false
}
