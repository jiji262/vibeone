package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage/collector"
)

func rebuildDiscoveryWinners(ctx context.Context, tx *sql.Tx,
	scope collector.DiscoveryIndexScope,
) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM discovery_record_winners
		WHERE source_id=? AND index_version=? AND parser_version=?`,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion); err != nil {
		return fmt.Errorf("clear discovery record winners: %w", err)
	}
	if _, err := tx.ExecContext(ctx, rebuildDiscoveryWinnersSQL,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion); err != nil {
		return fmt.Errorf("rebuild discovery record winners: %w", err)
	}
	return nil
}

const rebuildDiscoveryWinnersSQL = `INSERT INTO discovery_record_winners(
	source_id,index_version,parser_version,record_key,generation_id,path,line_number,end_offset,score)
	SELECT source_id,index_version,parser_version,record_key,generation_id,path,line_number,end_offset,score
	FROM (
		SELECT generations.source_id,generations.index_version,generations.parser_version,
			entries.record_key,generations.generation_id,generations.path,entries.line_number,
			entries.end_offset,entries.score,
			ROW_NUMBER() OVER(PARTITION BY entries.record_key
				ORDER BY entries.score DESC,generations.path ASC,entries.line_number ASC) AS rank
		FROM discovery_active_generations active
		JOIN discovery_record_generations generations ON generations.generation_id=active.generation_id
		JOIN discovery_record_entries entries ON entries.generation_id=active.generation_id
		WHERE active.source_id=? AND active.index_version=? AND active.parser_version=?
	) ranked WHERE rank=1`
