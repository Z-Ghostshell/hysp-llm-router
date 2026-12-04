package usage

import (
	"strings"
	"testing"
)

// Pre-existing llm_usage_records tables lack modality until migrateTableSQL runs.
// createTableSQL must not create indexes on columns that migrate adds later.
func TestUsageSchemaSQL_modalityIndexOnlyInMigrate(t *testing.T) {
	if strings.Contains(createTableSQL, "idx_llm_usage_modality_created") {
		t.Fatal("createTableSQL must not create modality index before migrate adds the column")
	}
	if !strings.Contains(migrateTableSQL, "ADD COLUMN IF NOT EXISTS modality") {
		t.Fatal("migrateTableSQL must add modality column")
	}
	idx := strings.Index(migrateTableSQL, "idx_llm_usage_modality_created")
	addCol := strings.Index(migrateTableSQL, "ADD COLUMN IF NOT EXISTS modality")
	if idx < 0 || addCol < 0 || idx < addCol {
		t.Fatal("migrateTableSQL must add modality column before creating modality index")
	}
}
