// Exact and near duplicates (spec §6.8). A cluster exists only once a second copy does. Exact
// copies share a text_hash; near copies are within a Hamming distance of 3 on the SimHash,
// found through the four 16-bit bands. Every step is idempotent: a member is counted only when
// its row was really inserted.

package analytics

import (
	"context"
	"strings"
	"time"

	"homedeck-server/backend/internal/knowledge"
	"homedeck-server/backend/internal/store"
)

const (
	nearWindow     = 30 * 24 * time.Hour
	nearCandidates = 256
)

type dupKeys struct{ textHash, simhash *int64 }

func keysFor(text *string) dupKeys {
	var keys dupKeys
	if text == nil {
		return keys
	}
	body := strings.TrimSpace(*text)
	if body == "" {
		return keys
	}
	if hash, ok := knowledge.TextHash(body); ok {
		keys.textHash = &hash
	}
	if fingerprint, ok := knowledge.SimHash64(body); ok {
		keys.simhash = &fingerprint
	}

	return keys
}

func bandArguments(fingerprint int64) ([]int16, []int32) {
	values := knowledge.Bands(fingerprint)
	bands := make([]int16, len(values))
	for index := range bands {
		bands[index] = int16(index)
	}

	return bands, values[:]
}

func same(a, b *int64) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// syncDups brings a message's hashes, bands and cluster membership in line with its text.
func (h *messageHandler) syncDups(ctx context.Context, row store.AnalyticsMessage) error {
	var keys dupKeys
	if row.Countable() {
		keys = keysFor(row.Text)
	}
	h.dups.Lock()
	defer h.dups.Unlock()

	return h.store.InAnalyticsTx(ctx, func(tx *store.AnalyticsTx) error {
		if row.Countable() {
			if err := storeKeys(ctx, tx, row, keys); err != nil {
				return err
			}
		}

		return reconcile(ctx, tx, row, keys)
	})
}

// removeDups takes deleted messages out of their clusters and bands.
func (h *messageHandler) removeDups(ctx context.Context, chatID int64, msgIDs []int64) error {
	h.dups.Lock()
	defer h.dups.Unlock()

	return h.store.InAnalyticsTx(ctx, func(tx *store.AnalyticsTx) error {
		for _, msgID := range msgIDs {
			fingerprint, err := tx.Simhash(ctx, chatID, msgID)
			if err != nil {
				return err
			}
			if fingerprint != nil {
				bands, values := bandArguments(*fingerprint)
				if err := tx.DeleteBands(ctx, chatID, msgID, bands, values); err != nil {
					return err
				}
			}
			if err := tx.LeaveCluster(ctx, chatID, msgID); err != nil {
				return err
			}
		}

		return nil
	})
}

func storeKeys(ctx context.Context, tx *store.AnalyticsTx, row store.AnalyticsMessage, keys dupKeys) error {
	if row.Simhash != nil && !same(row.Simhash, keys.simhash) {
		bands, values := bandArguments(*row.Simhash)
		if err := tx.DeleteBands(ctx, row.ChatID, row.MsgID, bands, values); err != nil {
			return err
		}
	}
	if err := tx.SetMessageKeys(ctx, row, keys.textHash, keys.simhash); err != nil {
		return err
	}
	if keys.simhash == nil {
		return nil
	}
	bands, values := bandArguments(*keys.simhash)

	return tx.InsertBands(ctx, row, *keys.simhash, bands, values)
}

func stillValid(membership store.DupMembership, keys dupKeys) bool {
	if membership.Exact {
		return keys.textHash != nil && same(membership.ClusterTextHash, keys.textHash)
	}

	return membership.ClusterSimhash != nil && keys.simhash != nil &&
		knowledge.IsNearCopy(*membership.ClusterSimhash, *keys.simhash)
}

func reconcile(ctx context.Context, tx *store.AnalyticsTx, row store.AnalyticsMessage, keys dupKeys) error {
	existing, err := tx.Membership(ctx, row.ChatID, row.MsgID)
	if err != nil {
		return err
	}
	if existing != nil {
		if stillValid(*existing, keys) {
			return nil
		}
		if err := tx.LeaveCluster(ctx, row.ChatID, row.MsgID); err != nil {
			return err
		}
	}
	if keys.textHash != nil {
		done, err := joinExact(ctx, tx, row, *keys.textHash)
		if err != nil || done {
			return err
		}
	}
	if keys.simhash == nil {
		return nil
	}

	return joinNear(ctx, tx, row, keys, *keys.simhash)
}

func join(ctx context.Context, tx *store.AnalyticsTx, clusterID int64, row store.AnalyticsMessage, exact bool) error {
	return tx.AddMember(ctx, clusterID, row.ChatID, row.MsgID, row.Date, exact)
}

func joinPartner(ctx context.Context, tx *store.AnalyticsTx, clusterID int64, partner store.DupPartner, exact bool) error {
	return tx.AddMember(ctx, clusterID, partner.ChatID, partner.MsgID, partner.Date, exact)
}

// joinExact says whether the message found an exact cluster or copy.
func joinExact(ctx context.Context, tx *store.AnalyticsTx, row store.AnalyticsMessage, hash int64) (bool, error) {
	cluster, err := tx.ClusterByHash(ctx, hash)
	if err != nil {
		return false, err
	}
	if cluster != nil {
		return true, join(ctx, tx, cluster.ClusterID, row, true)
	}
	partner, err := tx.ExactPartner(ctx, hash, row.ChatID, row.MsgID)
	if err != nil || partner == nil {
		return false, err
	}
	cluster, err = tx.ClusterOf(ctx, partner.ChatID, partner.MsgID)
	if err != nil {
		return false, err
	}
	var clusterID int64
	if cluster != nil {
		clusterID = cluster.ClusterID
	} else if clusterID, err = tx.CreateCluster(ctx, *partner, &hash); err != nil {
		return false, err
	}
	if err := joinPartner(ctx, tx, clusterID, *partner, true); err != nil {
		return false, err
	}

	return true, join(ctx, tx, clusterID, row, true)
}

// joinNear takes the earliest message within the window whose fingerprint is within the limit.
func joinNear(
	ctx context.Context, tx *store.AnalyticsTx, row store.AnalyticsMessage, keys dupKeys, fingerprint int64,
) error {
	bands, values := bandArguments(fingerprint)
	candidates, err := tx.NearCandidates(ctx, bands, values,
		row.Date.Add(-nearWindow), row.Date.Add(nearWindow), row.ChatID, row.MsgID, nearCandidates)
	if err != nil {
		return err
	}
	for _, partner := range candidates {
		if partner.Simhash == nil || !knowledge.IsNearCopy(*partner.Simhash, fingerprint) {
			continue
		}
		cluster, err := tx.ClusterOf(ctx, partner.ChatID, partner.MsgID)
		if err != nil {
			return err
		}
		var clusterID int64
		exact := false
		if cluster != nil {
			clusterID = cluster.ClusterID
			exact = keys.textHash != nil && same(cluster.TextHash, keys.textHash)
		} else if clusterID, err = tx.CreateCluster(ctx, partner, nil); err != nil {
			return err
		}
		if err := joinPartner(ctx, tx, clusterID, partner, false); err != nil {
			return err
		}

		return join(ctx, tx, clusterID, row, exact)
	}

	return nil
}
