package privstats

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
)

var (
	imageOCRAvailable      atomic.Bool
	ErrImageOCRUnavailable = errors.New("image OCR unavailable")
	enhancedAvailable      atomic.Bool
	ErrInvalidPolicy       = errors.New("invalid privacy policy")
	ErrPolicyConflict      = errors.New("privacy policy version conflict")
	ErrEnhancedUnavailable = errors.New("enhanced privacy unavailable")
	errPolicyUnavailable   = errors.New("privacy policy unavailable")
)

func SetEnhancedAvailable(available bool) { enhancedAvailable.Store(available) }

func SetImageOCRAvailable(available bool) { imageOCRAvailable.Store(available) }

type KeyPolicy struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Version  int64  `json:"version"`
	ImageOCR bool   `json:"image_ocr"`
}

type Policies struct {
	Keys              []KeyPolicy `json:"keys"`
	EnhancedAvailable bool        `json:"enhanced_available"`
	ImageOCRAvailable bool        `json:"image_ocr_available"`
}

const policyFields = `COALESCE(p.mode,'standard'), COALESCE(p.version,0), COALESCE(p.image_ocr,false)
 FROM api_keys k LEFT JOIN privacy_key_policy p ON p.key_id=k.id
 WHERE k.user_id=$1 AND k.deleted_at IS NULL`

func ListPolicies(ctx context.Context, userID int64) (*Policies, error) {
	r := active.Load()
	if r == nil || r.db == nil || userID <= 0 {
		return nil, errPolicyUnavailable
	}
	rows, err := r.db.QueryContext(ctx, `SELECT k.id,k.name,`+policyFields+` ORDER BY k.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &Policies{Keys: []KeyPolicy{}, EnhancedAvailable: enhancedAvailable.Load(), ImageOCRAvailable: imageOCRAvailable.Load()}
	for rows.Next() {
		var k KeyPolicy
		if err := rows.Scan(&k.ID, &k.Name, &k.Mode, &k.Version, &k.ImageOCR); err != nil {
			return nil, err
		}
		result.Keys = append(result.Keys, k)
	}
	return result, rows.Err()
}

// ResolvePolicy defaults only for an owned, live key with no policy row.
func ResolvePolicy(ctx context.Context, userID, keyID int64) (string, int64, error) {
	mode, version, _, err := ResolveMediaPolicy(ctx, userID, keyID)
	return mode, version, err
}

// ResolveMediaPolicy returns the persisted OCR choice even during an outage.
// The caller can continue text requests and reject images requiring unavailable OCR.
func ResolveMediaPolicy(ctx context.Context, userID, keyID int64) (string, int64, bool, error) {
	r := active.Load()
	if r == nil || r.db == nil || userID <= 0 || keyID <= 0 {
		return "", 0, false, errPolicyUnavailable
	}
	var mode string
	var version int64
	var ocr bool
	err := r.db.QueryRowContext(ctx, `SELECT `+policyFields+` AND k.id=$2`, userID, keyID).Scan(&mode, &version, &ocr)
	if err != nil {
		return "", 0, false, err
	}
	if mode != "standard" && mode != "enhanced" || version < 0 || (mode == "enhanced" || ocr) && version == 0 {
		return "", 0, false, ErrInvalidPolicy
	}
	if mode == "enhanced" && !enhancedAvailable.Load() {
		return "", 0, false, ErrEnhancedUnavailable
	}
	return mode, version, ocr, nil
}

// Lock ownership through the write. A missing owned row returns sql.ErrNoRows,
// while a failed compare-and-swap returns a row with a NULL version.
const savePolicySQL = `WITH owned AS (
 SELECT id,name FROM api_keys WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE
), created AS (
 INSERT INTO privacy_key_policy(key_id,mode,version,image_ocr)
 SELECT id,$3,1,COALESCE($5::boolean,false) FROM owned WHERE $4::bigint=0
 ON CONFLICT (key_id) DO NOTHING RETURNING version,image_ocr
), changed AS (
 UPDATE privacy_key_policy p SET mode=$3,version=p.version+1,image_ocr=COALESCE($5,p.image_ocr)
 FROM owned WHERE p.key_id=owned.id AND p.version=$4 AND $4>0 RETURNING p.version,p.image_ocr
)
SELECT name, COALESCE((SELECT version FROM created),(SELECT version FROM changed)),
 COALESCE((SELECT image_ocr FROM created),(SELECT image_ocr FROM changed),false) FROM owned`

func SavePolicy(ctx context.Context, userID, keyID int64, mode string, version int64) (*KeyPolicy, error) {
	return SaveMediaPolicy(ctx, userID, keyID, mode, version, nil)
}

// A nil imageOCR preserves the previous value in the same compare-and-swap.
func SaveMediaPolicy(ctx context.Context, userID, keyID int64, mode string, version int64, imageOCR *bool) (*KeyPolicy, error) {
	if imageOCR != nil && *imageOCR && !imageOCRAvailable.Load() {
		return nil, ErrImageOCRUnavailable
	}
	if userID <= 0 || keyID <= 0 || version < 0 || (mode != "standard" && mode != "enhanced") {
		return nil, ErrInvalidPolicy
	}
	if mode == "enhanced" && !enhancedAvailable.Load() {
		return nil, ErrEnhancedUnavailable
	}
	r := active.Load()
	if r == nil || r.db == nil {
		return nil, errPolicyUnavailable
	}
	k := &KeyPolicy{ID: keyID, Mode: mode}
	var next sql.NullInt64
	if err := r.db.QueryRowContext(ctx, savePolicySQL, userID, keyID, mode, version, imageOCR).Scan(&k.Name, &next, &k.ImageOCR); err != nil {
		return nil, err
	}
	if !next.Valid {
		return nil, ErrPolicyConflict
	}
	k.Version = next.Int64
	return k, nil
}
