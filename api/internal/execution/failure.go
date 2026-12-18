package execution

import (
	"archive/zip"
	"context"
	"errors"
	"syscall"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/acquisition"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/spatial"
	"github.com/jackc/pgx/v5/pgconn"
)

// FailureCategory maps typed failures to the same stable codes for stage
// records, worker logs and retries. Never persist raw provider or database text.
func FailureCategory(err error, fallback string) string {
	var failure *acquisition.Failure
	var db *pgconn.PgError
	switch {
	case errors.Is(err, context.Canceled):
		return "cancellation"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_expiration"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "storage_full"
	case errors.As(err, &failure):
		if _, ok := failureGuidance[string(failure.Detail)]; ok {
			return string(failure.Detail)
		}
		if _, ok := failureGuidance[string(failure.Kind)]; ok {
			return string(failure.Kind)
		}
	case errors.As(err, &db):
		switch db.Code {
		case "53100":
			return "storage_full"
		case "55P03", "40P01", "40001":
			return "database_busy"
		case "57014":
			return "database_interrupted"
		default:
			// Keep an established stage code for SQL errors without a
			// more specific recovery action (for example, checkpoint writes).
			if fallback == "pipeline_preparation_failed" || fallback == "publication_failed" {
				return "database_failure"
			}
			return fallback
		}
	case errors.Is(err, artifact.ErrCorrupt):
		return "artifact_corrupt"
	case errors.Is(err, artifact.ErrTooLarge):
		return "artifact_too_large"
	case errors.Is(err, zip.ErrFormat), errors.Is(err, zip.ErrChecksum), errors.Is(err, zip.ErrAlgorithm), errors.Is(err, spatial.ErrArchivePath):
		return "invalid_archive"
	case errors.Is(err, spatial.ErrArchiveSize):
		return "archive_limit"
	case errors.Is(err, spatial.ErrDatasetSelection):
		return "dataset_selection"
	case errors.Is(err, spatial.ErrTransformSize):
		return "transform_limit"
	case errors.Is(err, spatial.ErrTransform):
		return "transform_failure"
	case errors.Is(err, spatial.ErrFeatureSize):
		return "feature_limit"
	case errors.Is(err, spatial.ErrMissingField):
		return "missing_field"
	case errors.Is(err, spatial.ErrFieldConflict):
		return "field_conflict"
	case errors.Is(err, spatial.ErrMissingGeometry):
		return "missing_geometry"
	case errors.Is(err, spatial.ErrInvalidGeometry):
		return "invalid_geometry"
	case errors.Is(err, spatial.ErrMissingOutline):
		return "missing_state_outline"
	case errors.Is(err, spatial.ErrEmptyResult):
		return "empty_result"
	case errors.Is(err, spatial.ErrValidation):
		return "validation_failure"
	case errors.Is(err, spatial.ErrStage):
		return "stage_failure"
	}
	return fallback
}

// FailureMessage renders only allowlisted categories, including when an older
// execution row contains untrusted diagnostics.
func FailureMessage(category string) string {
	if message, ok := failureGuidance[category]; ok {
		return message + " (" + category + ")"
	}
	return "Load interrupted. Check the worker logs for this run."
}

var failureGuidance = map[string]string{
	"arcgis_index_mismatch":           "ArcGIS object IDs were missing, duplicated, truncated or inconsistent with the count. No replacement published.",
	"arcgis_count_invalid":            "ArcGIS count was absent, negative or above the worker feature limit.",
	"arcgis_batch_mismatch":           "ArcGIS returned different IDs or an incomplete feature batch. Check page size and layer edits.",
	"arcgis_page_limit":               "ArcGIS response exceeded the page byte limit. Reduce the request size.",
	"wfs_missing_count":               "WFS hits response omitted a feature count. Check the requested GML format and provider profile.",
	"plan_failure":                    "Cannot build the source plan. Check the state outline and source settings.",
	"worker_interrupted":              "The worker stopped during this attempt. Check the run for a replacement worker.",
	"network_unreachable":             "No route to the provider address. Check worker IPv4 and IPv6 connectivity.",
	"wfs_partition_limit":             "The state exceeds the WFS partition limit. Check the state boundary and grid.",
	"record_failure":                  "Check database connectivity and checkpoint write permissions.",
	"validate_failure":                "Check the transformed fields and geometry.",
	"prepare_failure":                 "Review the selected source and worker configuration.",
	"storage_full":                    "Free space or increase the storage quota before retrying.",
	"database_busy":                   "Another transaction blocked this load. Retry once it finishes.",
	"database_interrupted":            "The database stopped the operation. Check the statement timeout.",
	"database_failure":                "Check database availability, permissions and worker logs.",
	"artifact_corrupt":                "The download failed checksum verification. Fetch a fresh copy.",
	"artifact_too_large":              "Check the download size against the artifact limit.",
	"artifact_failure":                "Check storage permissions and available space.",
	"invalid_archive":                 "Check the source link and verify the ZIP contents and compression.",
	"archive_limit":                   "Check the uncompressed size and member count against the archive limits.",
	"dataset_selection":               "Check the archive member and layer names using Check link.",
	"transform_limit":                 "Check transformed output size against the worker limit.",
	"transform_failure":               "Check the GDAL format, source layer and coordinate system.",
	"feature_limit":                   "Check the largest feature against the staging size limit.",
	"missing_field":                   "A filter field is missing. Compare filters with Check link.",
	"field_conflict":                  "Check field names, types and mappings for conflicts.",
	"missing_geometry":                "Select a spatial layer with geometry.",
	"invalid_geometry":                "Check the source for empty or invalid geometry.",
	"missing_state_outline":           "Load the state boundary before retrying.",
	"empty_result":                    "Check the state, filters and source coverage. No features remained.",
	"validation_failure":              "Review geometry and field compatibility before retrying.",
	"stage_failure":                   "Check the input feature format and field mappings.",
	"cancellation":                    "The transfer was canceled. Start a new load to retry.",
	"deadline_expiration":             "The load timed out. Check provider speed and the worker deadline.",
	"http_rate_limited":               "Provider rate limit (429). Wait for the provider cooldown before resubmitting.",
	"provider_authentication_failure": "Check the provider credentials.",
	"provider_authorization_failure":  "Check access to this dataset with the provider.",
	"provider_server_failure":         "The provider returned a server error. Retry later.",
	"forbidden_destination":           "Verify the provider allowlist and redirect destination.",
	"invalid_request":                 "Check the source URL and service parameters.",
	"invalid_response":                "Verify the provider still returns the expected dataset.",
	"incomplete_acquisition":          "Incomplete data. Check for a truncated transfer, mismatched counts or missing feature IDs.",
	"empty_coverage":                  "Check whether the provider covers this area.",
	"provider_budget_unavailable":     "Check provider request limits and worker database access.",
	"network_failure":                 "Check the worker network and provider availability.",
	"dns_failure":                     "Check the provider hostname and DNS.",
	"connection_timeout":              "Check connectivity to the provider.",
	"connection_refused":              "The provider refused the connection. Check the endpoint.",
	"connection_reset":                "The provider disconnected. Retry the transfer.",
	"tls_failure":                     "Check the provider certificate and hostname.",
	"response_timeout":                "The provider did not respond in time. Retry later.",
	"extract_failure":                 "Check the source URL and provider response.",
	"persist_failure":                 "Check storage permissions and the downloaded file.",
	"publish_failure":                 "Check publication permissions and database locks.",
	"publication_failed":              "Check publication permissions and database locks.",
	"pipeline_preparation_failed":     "Check source configuration, prerequisites and worker logs.",
	"worker_attempts_exhausted":       "The worker ran out of retries. Review the run logs.",
	"interrupted_execution":           "The worker stopped. Check for a replacement attempt.",
	"job_record_missing":              "The queue record is missing. Verify job retention.",
	"publication_record_missing":      "Verify the installed dataset before starting another load.",
}
