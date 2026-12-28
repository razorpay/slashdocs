package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/razorpay/slashdocs/api/internal/auth"
	dbsqlc "github.com/razorpay/slashdocs/api/internal/db/sqlc"
	"github.com/razorpay/slashdocs/api/internal/repo"
)

// Every method that serves a request takes the owner, and its SQL filters by
// it. Only HighlightAnchorsBehind reads by document alone.

func highlightOwnerKey(documentID string, owner auth.Principal) string {
	return "highlights:" + documentID + ":" + string(owner.Type) + ":" + owner.ID
}

func highlightFrom(id, documentID, versionID, color string, anchorJSON []byte, seq int64, createdAt, updatedAt pgtype.Timestamptz) (repo.Highlight, error) {
	h := repo.Highlight{ID: id, DocumentID: documentID, VersionID: versionID, Color: color, Seq: seq, CreatedAt: pgTimeRFC3339(createdAt), UpdatedAt: pgTimeRFC3339(updatedAt)}
	return h, json.Unmarshal(anchorJSON, &h.Anchor)
}

func (s *Store) HighlightAnchorsBehind(ctx context.Context, documentID string) ([]repo.FollowedHighlight, error) {
	rows, err := s.q.ListHighlightAnchorsBehind(ctx, documentID)
	out := make([]repo.FollowedHighlight, 0, len(rows))
	for _, r := range rows {
		f := repo.FollowedHighlight{ID: r.ID, Seq: r.AnchorSeq}
		if json.Unmarshal(r.AnchorJson, &f.Anchor) == nil {
			out = append(out, f)
		}
	}
	return out, err
}

func (s *Store) MoveHighlightAnchors(ctx context.Context, moves []repo.FollowedHighlight, seq int64) error {
	p := dbsqlc.MoveHighlightAnchorsParams{Seq: seq}
	for _, m := range moves {
		b, err := json.Marshal(m.Anchor)
		if err != nil {
			return err
		}
		p.Ids, p.Was, p.Anchors = append(p.Ids, m.ID), append(p.Was, m.Seq), append(p.Anchors, b)
	}
	if len(p.Ids) == 0 {
		return nil
	}
	return s.q.MoveHighlightAnchors(ctx, p)
}

func (s *Store) ListHighlights(ctx context.Context, documentID string, owner auth.Principal) ([]repo.Highlight, error) {
	rows, err := s.q.ListHighlights(ctx, dbsqlc.ListHighlightsParams{DocumentID: documentID, PrincipalType: string(owner.Type), PrincipalID: owner.ID})
	if err != nil {
		return nil, err
	}
	out := make([]repo.Highlight, 0, len(rows))
	for _, r := range rows {
		h, err := highlightFrom(r.ID, r.DocumentID, r.CreatedOnVersionID, r.Color, r.AnchorJson, r.AnchorSeq, r.CreatedAt, r.UpdatedAt)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

func (s *Store) CreateHighlight(ctx context.Context, documentID, versionID, color string, anchor repo.Anchor, seq int64, trims []repo.HighlightTrim, owner auth.Principal) (repo.Highlight, error) {
	b, err := json.Marshal(anchor)
	if err != nil {
		return repo.Highlight{}, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return repo.Highlight{}, err
	}
	defer rollback(ctx, tx)
	q := s.q.WithTx(tx)
	// A discard of the open version moves its highlights to the version
	// before. The lock makes it see this one.
	versionDocumentID, err := q.KeyShareVersion(ctx, versionID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && versionDocumentID != documentID) {
		return repo.Highlight{}, repo.ErrNotFound
	}
	if err != nil {
		return repo.Highlight{}, err
	}
	// The creates of one reader in one document run one after the other, so
	// that the count below is the count at the insert.
	if err := q.LockHighlightOwner(ctx, highlightOwnerKey(documentID, owner)); err != nil {
		return repo.Highlight{}, err
	}
	if err := trimWithinLimit(ctx, q, documentID, owner, trims, seq); err != nil {
		return repo.Highlight{}, err
	}
	row, err := q.InsertHighlight(ctx, dbsqlc.InsertHighlightParams{ID: newID("hlt"), DocumentID: documentID, CreatedOnVersionID: versionID, PrincipalType: string(owner.Type), PrincipalID: owner.ID, Color: color, AnchorJson: b, AnchorSeq: seq, CreatedAt: pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}})
	if err != nil {
		return repo.Highlight{}, err
	}
	h, err := highlightFrom(row.ID, row.DocumentID, row.CreatedOnVersionID, row.Color, row.AnchorJson, row.AnchorSeq, row.CreatedAt, row.UpdatedAt)
	if err != nil {
		return repo.Highlight{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return repo.Highlight{}, err
	}
	return h, nil
}

// trimWithinLimit applies the trims, then checks that owner has room for one
// more highlight.
func trimWithinLimit(ctx context.Context, q *dbsqlc.Queries, documentID string, owner auth.Principal, trims []repo.HighlightTrim, seq int64) error {
	seen := map[string]bool{}
	for _, t := range trims {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		if err := applyHighlightTrim(ctx, q, documentID, owner, t, seq); err != nil {
			return err
		}
	}
	n, err := q.CountHighlights(ctx, dbsqlc.CountHighlightsParams{DocumentID: documentID, PrincipalType: string(owner.Type), PrincipalID: owner.ID})
	if err != nil {
		return err
	}
	if n >= repo.MaxHighlights {
		return repo.ErrTooManyHighlights
	}
	return nil
}

// applyHighlightTrim gives the highlight of the trim its anchors, which are on
// the document at seq. The first anchor keeps the id, and a second one is a
// new highlight with the same color and creation time. An id that owner does
// not have in the document is skipped.
func applyHighlightTrim(ctx context.Context, q *dbsqlc.Queries, documentID string, owner auth.Principal, t repo.HighlightTrim, seq int64) error {
	old, err := q.GetHighlightForUpdate(ctx, dbsqlc.GetHighlightForUpdateParams{ID: t.ID, DocumentID: documentID, PrincipalType: string(owner.Type), PrincipalID: owner.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(t.Anchors) == 0 {
		_, err := q.DeleteHighlight(ctx, dbsqlc.DeleteHighlightParams{ID: t.ID, DocumentID: documentID, PrincipalType: string(owner.Type), PrincipalID: owner.ID})
		return err
	}
	first, err := json.Marshal(t.Anchors[0])
	if err != nil {
		return err
	}
	if _, err := q.UpdateHighlightAnchor(ctx, dbsqlc.UpdateHighlightAnchorParams{ID: t.ID, DocumentID: documentID, PrincipalType: string(owner.Type), PrincipalID: owner.ID, AnchorJson: first, AnchorSeq: seq}); err != nil {
		return err
	}
	if len(t.Anchors) < 2 {
		return nil
	}
	second, err := json.Marshal(t.Anchors[1])
	if err != nil {
		return err
	}
	_, err = q.InsertHighlight(ctx, dbsqlc.InsertHighlightParams{ID: newID("hlt"), DocumentID: documentID, CreatedOnVersionID: old.CreatedOnVersionID, PrincipalType: string(owner.Type), PrincipalID: owner.ID, Color: old.Color, AnchorJson: second, AnchorSeq: seq, CreatedAt: old.CreatedAt})
	return err
}

func (s *Store) UpdateHighlightColor(ctx context.Context, documentID, id, color string, owner auth.Principal) (repo.Highlight, error) {
	row, err := s.q.UpdateHighlightColor(ctx, dbsqlc.UpdateHighlightColorParams{ID: id, DocumentID: documentID, PrincipalType: string(owner.Type), PrincipalID: owner.ID, Color: color})
	if errors.Is(err, pgx.ErrNoRows) {
		return repo.Highlight{}, repo.ErrNotFound
	}
	if err != nil {
		return repo.Highlight{}, err
	}
	return highlightFrom(row.ID, row.DocumentID, row.CreatedOnVersionID, row.Color, row.AnchorJson, row.AnchorSeq, row.CreatedAt, row.UpdatedAt)
}

func (s *Store) DeleteHighlight(ctx context.Context, documentID, id string, owner auth.Principal) error {
	n, err := s.q.DeleteHighlight(ctx, dbsqlc.DeleteHighlightParams{ID: id, DocumentID: documentID, PrincipalType: string(owner.Type), PrincipalID: owner.ID})
	if err != nil {
		return err
	}
	if n == 0 {
		return repo.ErrNotFound
	}
	return nil
}
