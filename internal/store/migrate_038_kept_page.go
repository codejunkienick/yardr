package store

import bolt "go.etcd.io/bbolt"

const oldTypePage = "page"

// migrateKeptPage rewrites published pages stored under type "page" (before
// schema 38) to TypePage ("kept-page"), freeing bead type "page" for depot
// flows. Only rows of type "page" in stage StagePage with at least one
// page-version note (IsPageVersion) are rewritten; every other row of type
// "page" is a depot's work bead and stays. Logged events are left as written.
func migrateKeptPage(tx *bolt.Tx, from uint64) error {
	if from >= 38 {
		return nil
	}
	var rows []*beadRow
	if err := each(tx, bBeads, "", func(_ []byte, r *beadRow) error {
		if r.Type != oldTypePage || r.Stage != StagePage {
			return nil
		}
		vers, err := pageVersions(tx, r)
		if err != nil || len(vers) == 0 {
			return err
		}
		r.Type = TypePage
		rows = append(rows, r)
		return nil
	}); err != nil {
		return err
	}
	for _, r := range rows {
		if err := put(tx, bBeads, r.UUID, r); err != nil {
			return err
		}
	}
	return nil
}
