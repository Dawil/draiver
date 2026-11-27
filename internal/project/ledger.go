package project

import (
	"strings"

	"github.com/Dawil/draiver/internal/store"
)

// IsRetiredLedgerSpec reports whether ticket's spec.md still carries the retired
// drv-037 `type: codebase` (a belief-store ledger). It is the one reader of that
// value left (drv-075): the migration uses it to find the ledgers it turns into
// investigations. Everything else loads such a ticket as an ordinary one
// (LoadType).
func IsRetiredLedgerSpec(root store.Root, ticket string) (bool, error) {
	spec, err := loadSpecMeta(root.SpecPath(ticket))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(spec.Type) == retiredLedgerType, nil
}
