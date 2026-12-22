package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"ts3client/internal/crypto"
	"ts3client/storage"
)

// IdentityService manages local TS3 identities, official .ini import/export, and Hashcash mining.
type IdentityService struct {
	app *App
}

// List returns metadata for all stored local identities (private keys are never exposed).
func (s *IdentityService) List(_ context.Context, _ ListIdentitiesReq) (ListIdentitiesResp, error) {
	items, err := s.app.store.Identities.List()
	if err != nil {
		return ListIdentitiesResp{}, mapError(err)
	}
	out := make([]IdentityDTO, len(items))
	for i, it := range items {
		out[i] = toIdentityDTO(it)
	}
	return ListIdentitiesResp{
		ConfigDir:  s.app.store.Dir(),
		Identities: out,
	}, nil
}

// Get finds a stored identity by exact ID or case-insensitive name.
func (s *IdentityService) Get(_ context.Context, req GetIdentityReq) (IdentityDTO, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return IdentityDTO{}, invalidArg("idOrName is required")
	}
	prof, err := s.app.store.Identities.Find(req.IDOrName)
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	return toIdentityDTO(prof), nil
}

// GetDefault returns the currently configured default identity.
func (s *IdentityService) GetDefault(_ context.Context, _ GetDefaultIdentityReq) (IdentityDTO, error) {
	prof, err := s.app.store.Identities.GetDefault()
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	return toIdentityDTO(prof), nil
}

// Create generates and stores a new P-256 identity mined to MinSecurityLevel (or settings default).
func (s *IdentityService) Create(ctx context.Context, req CreateIdentityReq) (IdentityDTO, error) {
	minLvl := req.MinSecurityLevel
	if minLvl < 0 {
		return IdentityDTO{}, invalidArg("minSecurityLevel cannot be negative")
	}
	if minLvl == 0 {
		if cfg, err := s.app.store.Settings.Load(); err == nil && cfg.DefaultMinSecurityLevel > 0 {
			minLvl = cfg.DefaultMinSecurityLevel
		}
	}
	prof, err := s.app.store.Identities.Create(ctx, storage.CreateIdentityOptions{
		Name:             req.Name,
		DefaultNickname:  req.DefaultNickname,
		PhoneticNickname: req.PhoneticNickname,
		MinSecurityLevel: minLvl,
		SetDefault:       req.SetDefault,
	})
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	return toIdentityDTO(prof), nil
}

// Update modifies metadata (name, defaultNickname, phoneticNickname) of an existing identity.
func (s *IdentityService) Update(_ context.Context, req UpdateIdentityReq) (IdentityDTO, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return IdentityDTO{}, invalidArg("idOrName is required")
	}
	prof, err := s.app.store.Identities.Find(req.IDOrName)
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	updated, err := s.app.store.Identities.Update(prof.ID, storage.UpdateIdentityOptions{
		Name:             req.Name,
		DefaultNickname:  req.DefaultNickname,
		PhoneticNickname: req.PhoneticNickname,
	})
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	return toIdentityDTO(updated), nil
}

// SetDefault marks an existing identity (by ID or name) as the default identity.
func (s *IdentityService) SetDefault(_ context.Context, req SetDefaultIdentityReq) (IdentityDTO, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return IdentityDTO{}, invalidArg("idOrName is required")
	}
	prof, err := s.app.store.Identities.Find(req.IDOrName)
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	if err := s.app.store.Identities.SetDefault(prof.ID); err != nil {
		return IdentityDTO{}, mapError(err)
	}
	fresh, err := s.app.store.Identities.Get(prof.ID)
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	return toIdentityDTO(fresh), nil
}

// Delete removes a stored identity by ID or name.
func (s *IdentityService) Delete(_ context.Context, req DeleteIdentityReq) (AckResp, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return AckResp{}, invalidArg("idOrName is required")
	}
	prof, err := s.app.store.Identities.Find(req.IDOrName)
	if err != nil {
		return AckResp{}, mapError(err)
	}
	if err := s.app.store.Identities.Delete(prof.ID); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// ImportINI imports an official TS3 .ini identity from either FilePath or raw INI Content.
func (s *IdentityService) ImportINI(_ context.Context, req ImportIdentityINIReq) (IdentityDTO, error) {
	return s.importINI(req, false)
}

func (s *IdentityService) importINI(req ImportIdentityINIReq, rejectDuplicateUID bool) (IdentityDTO, error) {
	filePath := strings.TrimSpace(req.FilePath)
	hasContent := strings.TrimSpace(req.Content) != ""
	if filePath == "" && !hasContent {
		return IdentityDTO{}, invalidArg("either filePath or content is required")
	}
	if filePath != "" && hasContent {
		return IdentityDTO{}, invalidArg("filePath and content are mutually exclusive")
	}

	opts := storage.ImportIdentityOptions{
		Name:               req.Name,
		DefaultNickname:    req.DefaultNickname,
		PhoneticNickname:   req.PhoneticNickname,
		SetDefault:         req.SetDefault,
		RejectDuplicateUID: rejectDuplicateUID,
	}

	var (
		prof storage.IdentityProfile
		err  error
	)
	if filePath != "" {
		prof, err = s.app.store.Identities.ImportTS3INIFile(filePath, opts)
	} else {
		prof, err = s.app.store.Identities.ImportTS3INI([]byte(req.Content), opts)
	}
	if err != nil {
		return IdentityDTO{}, mapError(err)
	}
	return toIdentityDTO(prof), nil
}

// ExportINI exports a stored identity into official TS3 .ini format, writing to FilePath when
// provided or returning Content directly in the response when FilePath is empty.
func (s *IdentityService) ExportINI(_ context.Context, req ExportIdentityINIReq) (ExportIdentityINIResp, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return ExportIdentityINIResp{}, invalidArg("idOrName is required")
	}
	prof, err := s.app.store.Identities.Find(req.IDOrName)
	if err != nil {
		return ExportIdentityINIResp{}, mapError(err)
	}

	filePath := strings.TrimSpace(req.FilePath)
	if filePath != "" {
		if err := s.app.store.Identities.ExportTS3INIFile(prof.ID, filePath); err != nil {
			return ExportIdentityINIResp{}, mapError(err)
		}
		return ExportIdentityINIResp{
			Identity: toIdentityDTO(prof),
			FilePath: filePath,
		}, nil
	}

	data, err := s.app.store.Identities.ExportTS3INI(prof.ID)
	if err != nil {
		return ExportIdentityINIResp{}, mapError(err)
	}
	return ExportIdentityINIResp{
		Identity: toIdentityDTO(prof),
		Content:  string(data),
	}, nil
}

// ImproveSecurityLevel mines a higher Hashcash security level while emitting throttled
// EventIdentityMiningProgress events on App. Cancellation preserves the highest discovered level.
func (s *IdentityService) ImproveSecurityLevel(ctx context.Context, req ImproveSecurityLevelReq) (ImproveSecurityLevelResp, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return ImproveSecurityLevelResp{}, invalidArg("idOrName is required")
	}
	if req.TargetLevel <= 0 || req.TargetLevel > 64 {
		return ImproveSecurityLevelResp{}, invalidArg("targetLevel %d out of range [1, 64]", req.TargetLevel)
	}

	prof, err := s.app.store.Identities.Find(req.IDOrName)
	if err != nil {
		return ImproveSecurityLevelResp{}, mapError(err)
	}

	var lastEmit time.Time
	updated, mineErr := s.app.store.Identities.ImproveSecurityLevel(ctx, prof.ID, req.TargetLevel, func(p crypto.MineProgress) {
		now := time.Now().UTC()
		if !p.Improved && !lastEmit.IsZero() && now.Sub(lastEmit) < DefaultMiningEventInterval {
			return
		}
		lastEmit = now
		s.app.bus.publish(Event{
			Name: EventIdentityMiningProgress,
			At:   now,
			Payload: IdentityMiningProgressEvent{
				IdentityID:   prof.ID,
				IdentityName: prof.Name,
				CurrentLevel: p.CurrentLevel,
				TargetLevel:  p.TargetLevel,
				KeyOffset:    p.KeyOffset,
				CursorOffset: p.CursorOffset,
				Attempts:     p.Attempts,
				ElapsedMs:    p.Elapsed.Milliseconds(),
				Improved:     p.Improved,
			},
		})
	})

	resp := ImproveSecurityLevelResp{
		Identity:  toIdentityDTO(updated),
		Completed: mineErr == nil,
		Canceled:  errors.Is(mineErr, context.Canceled) || errors.Is(mineErr, context.DeadlineExceeded),
	}
	if mineErr != nil {
		return resp, mapError(mineErr)
	}
	return resp, nil
}
