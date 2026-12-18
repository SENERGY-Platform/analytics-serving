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

package config

import (
	"fmt"

	sb_config_hdl "github.com/SENERGY-Platform/go-service-base/config-hdl"
	sb_config_types "github.com/SENERGY-Platform/go-service-base/config-hdl/types"
)

type PostgresConfig struct {
	Host string `json:"host" env_var:"POSTGRES_HOST"`
	Port int    `json:"port" env_var:"POSTGRES_PORT"`
	// PG_USER and PG_PASSWORD are the keys of the platform's postgres-credentials Secret.
	User     string                 `json:"user" env_var:"PG_USER"`
	Password sb_config_types.Secret `json:"password" env_var:"PG_PASSWORD"`
	Database string                 `json:"database" env_var:"POSTGRES_DB"`
	// Pool limits as in database/sql: MaxOpenConns 0 is unlimited, MaxIdleConns 0 keeps no idle connection.
	MaxOpenConns int `json:"max_open_conns" env_var:"POSTGRES_MAX_OPEN_CONNS"`
	MaxIdleConns int `json:"max_idle_conns" env_var:"POSTGRES_MAX_IDLE_CONNS"`
}

type InfluxConfig struct {
	Protocol string                 `json:"protocol" env_var:"INFLUX_DB_PROTO"`
	Host     string                 `json:"host" env_var:"INFLUX_DB_HOST"`
	Port     int                    `json:"port" env_var:"INFLUX_DB_PORT"`
	User     string                 `json:"user" env_var:"INFLUX_DB_USERNAME"`
	Password sb_config_types.Secret `json:"password" env_var:"INFLUX_DB_PASSWORD"`
}

type LoggerConfig struct {
	Level string `json:"level" env_var:"LOGGER_LEVEL"`
}

type CleanupConfig struct {
	WaitDuration string `json:"wait_duration" env_var:"CLEANUP_WAIT_DURATION"`
	Cron         string `json:"cron" env_var:"CLEANUP_CRON"`
}

type KafkaConfig struct {
	Bootstrap         string `json:"bootstrap" env_var:"KAFKA_BOOTSTRAP"`
	ReplicationFactor int    `json:"replication_factor" env_var:"KAFKA_REPLICATION_FACTOR"`
}

type Config struct {
	Logger                 LoggerConfig   `json:"logger" env_var:"LOGGER_CONFIG"`
	URLPrefix              string         `json:"url_prefix" env_var:"URL_PREFIX"`
	ServerPort             int            `json:"server_port" env_var:"SERVER_PORT"`
	Debug                  bool           `json:"debug" env_var:"DEBUG"`
	Driver                 string         `json:"driver" env_var:"DRIVER"`
	Postgres               PostgresConfig `json:"postgres" env_var:"POSTGRES_CONFIG"`
	MigrationInfo          string         `json:"migration_info" env_var:"MIGRATION_INFO"`
	Kafka                  KafkaConfig    `json:"kafka" env_var:"KAFKA_CONFIG"`
	PermissionV2Url        string         `json:"permission_v2_url" env_var:"PERMISSION_V2_URL"`
	PipelineApiUrl         string         `json:"pipeline_api_url" env_var:"PIPELINE_API_ENDPOINT"`
	ImportDeployApiUrl     string         `json:"import_deploy_api_url" env_var:"IMPORT_DEPLOY_API_ENDPOINT"`
	ExportDatabaseIdPrefix string         `json:"export_database_id_prefix" env_var:"EXPORT_DATABASE_ID_PREFIX"`
	CleanupConfig          CleanupConfig  `json:"cleanup_config" env_var:"CLEANUP_CONFIG"`
	InfluxConfig           InfluxConfig   `json:"influx_config" env_var:"INFLUX_CONFIG"`
	ApiDocsProviderBaseUrl string         `json:"api_docs_provider_base_url" env_var:"API_DOCS_PROVIDER_BASE_URL"`
	// SwappedFilterIdHandling decides what happens to an operatorId Filter sent as <operator id>:<pipeline id>, the
	// order analytics-flow-engine uses: SwappedFilterIdReject or SwappedFilterIdCorrect.
	SwappedFilterIdHandling string `json:"swapped_filter_id_handling" env_var:"SWAPPED_FILTER_ID_HANDLING"`
}

// Values of Config.SwappedFilterIdHandling.
const (
	// SwappedFilterIdReject answers a swapped filter with 400.
	SwappedFilterIdReject = "reject"
	// SwappedFilterIdCorrect swaps the parts back and creates the export with the corrected filter.
	SwappedFilterIdCorrect = "correct"
)

func New(path string) (*Config, error) {
	cfg := Config{
		ServerPort: 8000,
		URLPrefix:  "",
		Debug:      false,
		Driver:     "ew",
		Postgres: PostgresConfig{
			Host:         "localhost",
			Port:         5432,
			User:         "serving",
			Password:     "serving",
			Database:     "serving",
			MaxOpenConns: 25,
			MaxIdleConns: 10,
		},
		InfluxConfig: InfluxConfig{
			Protocol: "http",
			Host:     "localhost",
			Port:     8086,
			User:     "root",
			Password: "",
		},
		MigrationInfo: "",
		Kafka: KafkaConfig{
			Bootstrap:         "localhost:9092",
			ReplicationFactor: 2,
		},
		ExportDatabaseIdPrefix: "",
		CleanupConfig: CleanupConfig{
			WaitDuration: "10s",
			Cron:         "0 1 * * *",
		},
		ApiDocsProviderBaseUrl:  "",
		SwappedFilterIdHandling: SwappedFilterIdReject,
	}
	err := sb_config_hdl.Load(&cfg, nil, envTypeParser, nil, path)
	if err != nil {
		return &cfg, err
	}
	switch cfg.SwappedFilterIdHandling {
	case "":
		// an empty value in the env or the file means the default
		cfg.SwappedFilterIdHandling = SwappedFilterIdReject
	case SwappedFilterIdReject, SwappedFilterIdCorrect:
	default:
		return &cfg, fmt.Errorf("swapped_filter_id_handling must be %q or %q, got %q", SwappedFilterIdReject, SwappedFilterIdCorrect, cfg.SwappedFilterIdHandling)
	}
	return &cfg, nil
}
