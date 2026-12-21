package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/i18n"
)

type settingsBatchKey struct{}

type batchRevisionStore interface {
	SettingsWithRevisions(context.Context, map[string]any) (map[string]int64, error)
	CompareSettingsRevisions(context.Context, map[string]int64, map[string]any) (map[string]int64, bool, error)
}

// Each dry run owns its write set. Fence the rows before preparing any item so
// a change during validation cannot be mistaken for the approved starting point.
type settingsBatch struct {
	store         batchRevisionStore
	rows          map[string]any
	expected      map[string]int64
	values        map[string]any
	receipts      map[string]string
	profile       []*reversibleSetting
	directions    map[string]*direction
	publishLayout func(context.Context)
	fold          bool
	err           error
}

func (s *Service) beginSettingsBatch(ctx context.Context, req settings.BatchRequest) (context.Context, error) {
	if len(req.Changes()) == 1 && req.Changes()[0].Key() != settings.UIPlacementsKey {
		return ctx, nil
	}
	b := &settingsBatch{rows: map[string]any{}, values: map[string]any{}, receipts: map[string]string{}}
	for _, change := range req.Changes() {
		key := change.Key()
		switch {
		case key == trustSetting, key == "web.fonts.sans", key == "web.fonts.mono":
			b.rows[key] = new(json.RawMessage)
		case key == settings.UIPlacementsKey:
			b.rows[s.layoutSetting().StorageKey(ctx)] = new(json.RawMessage)
			b.rows[settings.ProfileKey] = new(json.RawMessage)
		case strings.HasPrefix(key, "direction."):
			b.rows[directionsKey] = &b.directions
			b.rows[settings.ProfileKey] = new(json.RawMessage)
		case strings.HasPrefix(key, models.ModelKeyPrefix), key == "assistant.launcher", strings.HasPrefix(key, "model_profiles."):
			// The effective binding also depends on parent purposes and the provider list.
			for _, id := range models.ModelCategoryIDs {
				b.rows[models.ModelRecordKey(id)] = new(models.ModelRecord)
			}
			if id, ok := strings.CutPrefix(key, models.ModelKeyPrefix); ok {
				b.rows[models.ModelRecordKey(id)] = new(models.ModelRecord)
			}
			if strings.HasPrefix(key, "model_profiles.") {
				b.rows[models.ModelProfilesKey] = new(json.RawMessage)
				b.rows[models.ModelProfileStateKey] = new(models.ModelProfileState)
			}
			b.rows[models.LaunchersManagedKey] = new(json.RawMessage)
			b.rows[settings.ProfileKey] = new(json.RawMessage)
		default:
			b.rows[settings.ProfileKey] = new(json.RawMessage)
		}
	}
	var ok bool
	b.store, ok = s.store().(batchRevisionStore)
	if ok {
		var err error
		b.expected, err = b.store.SettingsWithRevisions(ctx, b.rows)
		if err != nil {
			return nil, err
		}
	}
	return context.WithValue(ctx, settingsBatchKey{}, b), nil
}

func (b *settingsBatch) stage(ctx context.Context, key string, ch *ownChange) {
	if b.err != nil || b.store == nil {
		return
	}
	b.receipts[key] = "Saved " + key + "."
	switch {
	case ch.stage != nil:
		b.err = ch.stage(b)
	case ch.modelPatch != nil:
		patch := ch.modelPatch
		row := models.ModelRecordKey(patch.Purpose().ID)
		old, ok := b.rows[row].(*models.ModelRecord)
		if !ok || old.Revision != patch.Revision() {
			b.err = approvalops.ErrStale
			return
		}
		if models.ExternalProvider(patch.Binding().Provider) {
			b.err = i18n.Err("external-adapter.purpose_unsupported")
			return
		}
		old.Binding = patch.Binding()
		old.Revision++
		b.values[row] = *old
	case ch.modelProfileWrite:
		state := b.rows[models.ModelProfileStateKey].(*models.ModelProfileState)
		plan := models.OwnerProfilePlanFrom(ctx)
		state.RecordBatchEdit(plan.Profiles, ch.profileAfter, time.Now().UTC())
		b.values[models.ModelProfileStateKey] = state
		b.values[models.ModelProfilesKey] = &plan.Profiles
	case key == "web.fonts.sans" || key == "web.fonts.mono":
		b.values[key] = json.RawMessage(ch.preview.after)
		b.receipts[key] = ch.preview.after
	default:
		if b.fold && key == "assistant.main_background_folded" {
			b.err = errors.New("conflicting background visibility changes")
			return
		}
		edit := ch.batchProfile
		if edit == nil {
			edit = ch.reversible
		}
		if edit == nil || edit.assign == nil || edit.customSave != nil {
			b.err = fmt.Errorf("%s requires a separate settings call", key)
			return
		}
		b.profile = append(b.profile, edit)
		if edit.applied != "" {
			b.receipts[key] = edit.applied
		}
	}
}

func (s *Service) prepareSettingsCommit(ctx context.Context, trust map[string]bool) (settings.BatchCommit, error) {
	b, _ := ctx.Value(settingsBatchKey{}).(*settingsBatch)
	if b == nil || b.store == nil {
		return nil, errors.New("batch changes require atomic settings storage")
	}
	if b.err != nil {
		return nil, b.err
	}
	if trust != nil {
		b.values[trustSetting] = slices.Sorted(maps.Keys(trust))
		if len(trust) == 0 {
			b.values[trustSetting] = []string{}
		}
	}
	return func(ctx context.Context) (map[string]string, error) {
		if len(b.profile) == 0 {
			if err := b.commit(ctx, s, nil); err != nil {
				return nil, err
			}
		} else {
			// Use the normal profile writer so cache publication, migrations and
			// notifications still follow a confirmed database commit.
			_, err := s.updateSettingsSave(ctx, func(v *Settings) error {
				for _, edit := range b.profile {
					if err := edit.assign(v); err != nil {
						return err
					}
				}
				return nil
			}, func(ctx context.Context, w settings.ProfileEdit, profile storedSettings) error {
				b.values[settings.ProfileKey] = profile
				return b.commit(ctx, s, &w)
			})
			if errors.Is(err, settings.ErrProfileConflict) {
				return nil, approvalops.ErrStale
			}
			if err != nil {
				return nil, err
			}
			for _, edit := range b.profile {
				if edit.afterSave != nil {
					edit.afterSave(ctx)
				}
			}
			if len(b.profile) != 1 || b.profile[0].menu == nil {
				s.settingsChanged(ctx)
			}
		}
		if b.publishLayout != nil {
			b.publishLayout(ctx)
		}
		if b.values[directionsKey] != nil {
			s.directionsSoon()
		}
		if state, ok := b.values[models.ModelProfileStateKey].(*models.ModelProfileState); ok {
			s.ProfileChanged(ctx)
			s.models().ProfileEvent(ctx, state.Active)
		}
		return b.receipts, nil
	}, nil
}

// Keep the ordinary writers out of their read-modify-write sections during
// the comparison. The database checks concurrent writers on other managers.
func (b *settingsBatch) commit(ctx context.Context, s *Service, w *settings.ProfileEdit) error {
	if b.values[models.ModelProfilesKey] != nil {
		models := s.models()
		models.LockModels()
		defer models.UnlockModels()
	}
	if b.values[trustSetting] != nil {
		s.tasks.trustMu.Lock()
		defer s.tasks.trustMu.Unlock()
	}
	if b.values[directionsKey] != nil {
		s.directions.mu.Lock()
		defer s.directions.mu.Unlock()
	}
	if w != nil && settings.Conditional(w.Store()) {
		if w.Revision() != b.expected[settings.ProfileKey] {
			return approvalops.ErrStale
		}
		for k, rev := range b.expected {
			if err := w.ExpectRevision(k, rev); err != nil {
				return err
			}
		}
		if err := w.Put(ctx, b.values); err != nil {
			return err
		}
	} else {
		_, saved, err := b.store.CompareSettingsRevisions(ctx, b.expected, b.values)
		if err != nil {
			return err
		}
		if !saved {
			return approvalops.ErrStale
		}
	}
	if b.values[directionsKey] != nil {
		s.directions.loaded = false
		s.directions.seats.Invalidate()
	}
	return nil
}
