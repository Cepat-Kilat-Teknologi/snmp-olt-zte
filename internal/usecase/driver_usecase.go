package usecase

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/driver"
	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/repository"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/metrics"
	"github.com/gosnmp/gosnmp"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

// driverUsecase implements OnuUseCaseInterface for any pluggable driver.OLTDriver,
// providing shared Redis caching, singleflight coalescing, pagination, cache
// invalidation, pre-warming, and standard-MIB uplink detection.
type driverUsecase struct {
	drv             driver.OLTDriver
	snmpRepository  repository.SnmpRepositoryInterface
	redisRepository repository.OnuRedisRepositoryInterface
	cfg             *config.Config
	oltID           string
	sg              singleflight.Group
}

var (
	uplinkSlotPortRegex = regexp.MustCompile(`(?i)^(?:x?ge|sfp|eth)(\d+)/(\d+)$`)
	uplinkPortOnlyRegex = regexp.MustCompile(`(?i)^(?:x?ge|x?g|sfp|eth)(\d+)$`)
)

func parseUplinkLocation(name string) (shelf, slot, port int) {
	if uIdx := strings.IndexAny(name, "_- "); uIdx >= 0 {
		if m := uplinkNameRegex.FindStringSubmatch(strings.TrimSpace(name[uIdx+1:])); m != nil {
			shelf, _ = strconv.Atoi(m[1])
			slot, _ = strconv.Atoi(m[2])
			port, _ = strconv.Atoi(m[3])
			return shelf, slot, port
		}
	}
	trimmed := strings.TrimSpace(name)
	if m := uplinkSlotPortRegex.FindStringSubmatch(trimmed); m != nil {
		slot, _ = strconv.Atoi(m[1])
		port, _ = strconv.Atoi(m[2])
		return 1, slot, port
	}
	if m := uplinkPortOnlyRegex.FindStringSubmatch(trimmed); m != nil {
		port, _ = strconv.Atoi(m[1])
		return 1, 1, port
	}
	return 0, 0, 0
}

// NewDriverUsecaseForOLT constructs a vendor-agnostic usecase backed by drv.
func NewDriverUsecaseForOLT(
	drv driver.OLTDriver,
	snmpRepository repository.SnmpRepositoryInterface,
	redisRepository repository.OnuRedisRepositoryInterface,
	cfg *config.Config,
	oltID string,
) OnuUseCaseInterface {
	return &driverUsecase{
		drv:             drv,
		snmpRepository:  snmpRepository,
		redisRepository: redisRepository,
		cfg:             cfg,
		oltID:           oltID,
	}
}

func (u *driverUsecase) cacheKey(base string) string {
	if u.oltID == "" {
		return base
	}
	return "olt_" + u.oltID + "_" + base
}

func (u *driverUsecase) maxOnuPerPon() int {
	if m := u.drv.MaxOnuPerPon(); m > 0 {
		return m
	}
	return MaxOnuIDPerPon
}

func (u *driverUsecase) doShared(
	ctx context.Context, key string, fn func(workCtx context.Context) (interface{}, error),
) (interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ch := u.sg.DoChan(key, func() (res interface{}, err error) {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("shared_work_panicked", zap.String("key", key), zap.Any("panic", r), zap.Stack("stack"))
				err = fmt.Errorf("shared work panicked: %v", r)
			}
		}()
		workCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), backgroundRefreshTimeout)
		defer cancel()
		return fn(workCtx)
	})
	select {
	case shared := <-ch:
		return shared.Val, shared.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (u *driverUsecase) validateBoardPon(boardID, ponID int) error {
	if _, err := u.cfg.GetBoardPonConfig(boardID, ponID); err != nil {
		return apperrors.NewConfigError("invalid board/pon combination", err)
	}
	return nil
}

func (u *driverUsecase) GetByBoardIDAndPonID(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	if err := u.validateBoardPon(boardID, ponID); err != nil {
		return nil, err
	}

	key := fmt.Sprintf("drv-onuinfo-b%d-p%d", boardID, ponID)
	result, err := u.doShared(ctx, key, func(workCtx context.Context) (interface{}, error) {
		redisKey := u.cacheKey(GenerateRedisKey(RedisKeyTypeONUInfo, boardID, ponID))
		if cached, cacheErr := u.redisRepository.GetONUInfoList(workCtx, redisKey); cacheErr == nil && cached != nil {
			ttl, ttlErr := u.redisRepository.GetTTL(workCtx, redisKey)
			if ttlErr == nil && ttl > 0 && ttl < time.Duration(u.cfg.CacheCfg.ONUInfoTTL/5)*time.Second {
				refreshKey := fmt.Sprintf("drv-refresh-onuinfo-b%d-p%d", boardID, ponID)
				u.sg.DoChan(refreshKey, func() (res interface{}, err error) {
					defer func() {
						if r := recover(); r != nil {
							logger.Error("background_refresh_panicked", zap.String("key", refreshKey), zap.Any("panic", r), zap.Stack("stack"))
							err = fmt.Errorf("background refresh panicked: %v", r)
						}
					}()
					refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(workCtx), backgroundRefreshTimeout)
					defer cancel()
					if list, fetchErr := u.drv.FetchBoardPonONUs(refreshCtx, boardID, ponID); fetchErr == nil {
						_ = u.redisRepository.SaveONUInfoList(refreshCtx, redisKey, u.cfg.CacheCfg.ONUInfoTTL, list)
					}
					return nil, nil
				})
			}
			return cached, nil
		}

		list, fetchErr := u.drv.FetchBoardPonONUs(workCtx, boardID, ponID)
		if fetchErr != nil {
			return nil, fetchErr
		}

		saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(workCtx), 5*time.Second)
		if saveErr := u.redisRepository.SaveONUInfoList(saveCtx, redisKey, u.cfg.CacheCfg.ONUInfoTTL, list); saveErr != nil {
			logger.WithRequestID(workCtx).Error("redis_save_onu_info_failed", zap.Error(saveErr), zap.String("redis_key", redisKey))
		}
		cancelSave()

		return list, nil
	})
	if err != nil {
		return nil, err
	}
	return result.([]model.ONUInfoPerBoard), nil
}

func (u *driverUsecase) GetByBoardIDPonIDAndOnuID(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	if err := u.validateBoardPon(boardID, ponID); err != nil {
		return model.ONUCustomerInfo{}, err
	}
	key := fmt.Sprintf("drv-onu:%d:%d:%d", boardID, ponID, onuID)
	result, err := u.doShared(ctx, key, func(workCtx context.Context) (interface{}, error) {
		return u.drv.FetchONUDetail(workCtx, boardID, ponID, onuID)
	})
	if err != nil {
		return model.ONUCustomerInfo{}, err
	}
	return result.(model.ONUCustomerInfo), nil
}

func (u *driverUsecase) GetEmptyOnuID(ctx context.Context, boardID, ponID int) ([]model.OnuID, error) {
	if err := u.validateBoardPon(boardID, ponID); err != nil {
		return nil, err
	}
	noCache := NoCacheFromContext(ctx)
	key := fmt.Sprintf("drv-empty_onu_id:%d:%d:nocache=%t", boardID, ponID, noCache)

	result, err := u.doShared(ctx, key, func(workCtx context.Context) (interface{}, error) {
		redisKey := u.cacheKey(GenerateRedisKey(RedisKeyTypeEmptyOnuID, boardID, ponID))
		if !noCache {
			if cached, cacheErr := u.redisRepository.GetOnuIDCtx(workCtx, redisKey); cacheErr == nil && cached != nil {
				return cached, nil
			}
		}

		occupied, fetchErr := u.drv.FetchOccupiedOnuIDs(workCtx, boardID, ponID)
		if fetchErr != nil {
			return nil, fetchErr
		}
		emptyList := buildEmptyOnuIDList(boardID, ponID, u.maxOnuPerPon(), occupied)

		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(workCtx), 5*time.Second)
		if saveErr := u.redisRepository.SetOnuIDCtx(saveCtx, redisKey, u.cfg.CacheCfg.EmptyOnuIDTTL, emptyList); saveErr != nil {
			logger.WithRequestID(workCtx).Error("redis_save_empty_onu_ids_failed", zap.Error(saveErr), zap.String("redis_key", redisKey))
		}
		cancel()
		return emptyList, nil
	})
	if err != nil {
		return nil, err
	}
	return result.([]model.OnuID), nil
}

func (u *driverUsecase) GetOnuIDAndSerialNumber(ctx context.Context, boardID, ponID int) ([]model.OnuSerialNumber, error) {
	if err := u.validateBoardPon(boardID, ponID); err != nil {
		return nil, err
	}
	noCache := NoCacheFromContext(ctx)
	key := fmt.Sprintf("drv-onu_id_sn:%d:%d:nocache=%t", boardID, ponID, noCache)

	result, err := u.doShared(ctx, key, func(workCtx context.Context) (interface{}, error) {
		redisKey := u.cacheKey(fmt.Sprintf("board_%d_pon_%d_serial_list", boardID, ponID))
		if !noCache {
			if cached, cacheErr := u.redisRepository.GetONUSerialList(workCtx, redisKey); cacheErr == nil && cached != nil {
				return cached, nil
			}
		}

		list, fetchErr := u.drv.FetchOnuSerials(workCtx, boardID, ponID)
		if fetchErr != nil {
			return nil, fetchErr
		}

		partial := false
		for _, item := range list {
			if item.SerialError {
				partial = true
				break
			}
		}
		if !partial {
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(workCtx), 5*time.Second)
			if saveErr := u.redisRepository.SaveONUSerialList(saveCtx, redisKey, u.cfg.CacheCfg.ONUInfoTTL, list); saveErr != nil {
				logger.WithRequestID(workCtx).Error("redis_save_onu_serial_list_failed", zap.Error(saveErr), zap.String("redis_key", redisKey))
			}
			cancel()
		}
		return list, nil
	})
	if err != nil {
		return nil, err
	}
	return result.([]model.OnuSerialNumber), nil
}

func (u *driverUsecase) UpdateEmptyOnuID(ctx context.Context, boardID, ponID int) error {
	if err := u.validateBoardPon(boardID, ponID); err != nil {
		return err
	}
	key := fmt.Sprintf("drv-update_empty_onu_id:%d:%d", boardID, ponID)
	_, err := u.doShared(ctx, key, func(workCtx context.Context) (interface{}, error) {
		occupied, fetchErr := u.drv.FetchOccupiedOnuIDs(workCtx, boardID, ponID)
		if fetchErr != nil {
			return nil, fetchErr
		}
		emptyList := buildEmptyOnuIDList(boardID, ponID, u.maxOnuPerPon(), occupied)
		redisKey := u.cacheKey(GenerateRedisKey(RedisKeyTypeEmptyOnuID, boardID, ponID))
		if saveErr := u.redisRepository.SetOnuIDCtx(workCtx, redisKey, u.cfg.CacheCfg.EmptyOnuIDTTL, emptyList); saveErr != nil {
			return nil, apperrors.NewRedisError("Set", saveErr)
		}
		return nil, nil
	})
	return err
}

func (u *driverUsecase) GetByBoardIDAndPonIDWithPagination(ctx context.Context, boardID, ponID, pageIndex, pageSize int) ([]model.ONUInfoPerBoard, int, error) {
	allOnus, err := u.GetByBoardIDAndPonID(ctx, boardID, ponID)
	if err != nil {
		return nil, 0, err
	}
	count := len(allOnus)
	if pageIndex-1 > count/pageSize {
		return []model.ONUInfoPerBoard{}, count, nil
	}
	startIndex := (pageIndex - 1) * pageSize
	if startIndex >= count {
		return []model.ONUInfoPerBoard{}, count, nil
	}
	endIndex := startIndex + pageSize
	if endIndex > count {
		endIndex = count
	}
	return allOnus[startIndex:endIndex], count, nil
}

func (u *driverUsecase) DeleteCache(ctx context.Context, boardID, ponID int) error {
	if err := u.validateBoardPon(boardID, ponID); err != nil {
		return apperrors.NewValidationError("invalid board/pon combination",
			map[string]interface{}{"board_id": boardID, "pon_id": ponID})
	}
	redisKey := u.cacheKey(GenerateRedisKey(RedisKeyTypeONUInfo, boardID, ponID))
	if err := u.redisRepository.Delete(ctx, redisKey); err != nil {
		return apperrors.NewRedisError("delete cache", err)
	}
	serialKey := u.cacheKey(fmt.Sprintf("board_%d_pon_%d_serial_list", boardID, ponID))
	_ = u.redisRepository.Delete(ctx, serialKey)
	emptyKey := u.cacheKey(GenerateRedisKey(RedisKeyTypeEmptyOnuID, boardID, ponID))
	_ = u.redisRepository.Delete(ctx, emptyKey)
	if inv, ok := u.drv.(driver.PonCacheInvalidator); ok {
		inv.InvalidatePonCache(boardID, ponID)
	}
	return nil
}

func (u *driverUsecase) InvalidateONUCache(ctx context.Context, boardID, ponID, onuID int) error {
	_ = u.redisRepository.Delete(ctx, u.cacheKey(GenerateONUDetailRedisKey(boardID, ponID, onuID)))
	_ = u.redisRepository.Delete(ctx, u.cacheKey(GenerateRedisKey(RedisKeyTypeONUInfo, boardID, ponID)))
	_ = u.redisRepository.Delete(ctx, u.cacheKey(fmt.Sprintf("board_%d_pon_%d_serial_list", boardID, ponID)))
	_ = u.redisRepository.Delete(ctx, u.cacheKey(GenerateRedisKey(RedisKeyTypeEmptyOnuID, boardID, ponID)))
	if inv, ok := u.drv.(driver.PonCacheInvalidator); ok {
		inv.InvalidatePonCache(boardID, ponID)
	}
	return nil
}

func (u *driverUsecase) GetUplinkTopology(ctx context.Context) (topo *model.UplinkTopology, err error) {
	defer metrics.RecordSNMPOperation("walk", time.Now(), &err)

	result, sgErr := u.doShared(ctx, u.cacheKey("uplink_topology"), func(workCtx context.Context) (interface{}, error) {
		type portRow struct {
			name string
			kind string
		}
		ports := make(map[int]*portRow)
		if walkErr := u.snmpRepository.BulkWalk(workCtx, config.OidIfName, func(pdu gosnmp.SnmpPDU) error {
			idx := trailingIndex(pdu.Name)
			if idx < 0 {
				return nil
			}
			name := pduString(pdu.Value)
			if kind, ok := u.drv.ClassifyUplinkPort(name); ok {
				ports[idx] = &portRow{name: name, kind: kind}
			}
			return nil
		}); walkErr != nil {
			return nil, apperrors.NewSNMPError("walk", walkErr)
		}

		admin := make(map[int]int)
		oper := make(map[int]int)
		speed := make(map[int]int)

		_ = u.snmpRepository.BulkWalk(workCtx, config.OidIfAdminStatus, func(pdu gosnmp.SnmpPDU) error {
			if idx := trailingIndex(pdu.Name); idx >= 0 {
				if _, ok := ports[idx]; ok {
					admin[idx] = toInt(pdu.Value)
				}
			}
			return nil
		})
		_ = u.snmpRepository.BulkWalk(workCtx, config.OidIfOperStatus, func(pdu gosnmp.SnmpPDU) error {
			if idx := trailingIndex(pdu.Name); idx >= 0 {
				if _, ok := ports[idx]; ok {
					oper[idx] = toInt(pdu.Value)
				}
			}
			return nil
		})
		_ = u.snmpRepository.BulkWalk(workCtx, config.OidIfHighSpeed, func(pdu gosnmp.SnmpPDU) error {
			if idx := trailingIndex(pdu.Name); idx >= 0 {
				if _, ok := ports[idx]; ok {
					speed[idx] = toInt(pdu.Value)
				}
			}
			return nil
		})

		// ENTITY-MIB is best-effort for pizza-box EPON OLTs that may not expose it.
		classByIdx := make(map[int]int)
		descrByIdx := make(map[int]string)
		if classErr := u.snmpRepository.BulkWalk(workCtx, config.OidEntPhysicalClass, func(pdu gosnmp.SnmpPDU) error {
			if idx := trailingIndex(pdu.Name); idx >= 0 {
				classByIdx[idx] = toInt(pdu.Value)
			}
			return nil
		}); classErr == nil {
			_ = u.snmpRepository.BulkWalk(workCtx, config.OidEntPhysicalDescr, func(pdu gosnmp.SnmpPDU) error {
				if idx := trailingIndex(pdu.Name); idx >= 0 {
					descrByIdx[idx] = pduString(pdu.Value)
				}
				return nil
			})
		}

		out := &model.UplinkTopology{
			Cards: make([]model.UplinkCard, 0),
			Ports: make([]model.UplinkPort, 0, len(ports)),
		}
		for idx, p := range ports {
			port := model.UplinkPort{
				Name:        p.name,
				Kind:        p.kind,
				AdminStatus: statusString(admin[idx]),
				OperStatus:  statusString(oper[idx]),
				SpeedMbps:   speed[idx],
			}
			port.Shelf, port.Slot, port.Port = parseUplinkLocation(p.name)
			out.Ports = append(out.Ports, port)
		}
		for idx, class := range classByIdx {
			if class != entPhysicalClassModule {
				continue
			}
			descr := descrByIdx[idx]
			out.Cards = append(out.Cards, model.UplinkCard{
				EntIndex: idx,
				Slot:     idx/10 - 1,
				Type:     descr,
				Role:     cardRole(descr),
			})
		}
		sort.Slice(out.Ports, func(i, j int) bool {
			if out.Ports[i].Slot != out.Ports[j].Slot {
				return out.Ports[i].Slot < out.Ports[j].Slot
			}
			if out.Ports[i].Port != out.Ports[j].Port {
				return out.Ports[i].Port < out.Ports[j].Port
			}
			return out.Ports[i].Name < out.Ports[j].Name
		})
		sort.Slice(out.Cards, func(i, j int) bool {
			return out.Cards[i].Slot < out.Cards[j].Slot
		})
		if len(out.Cards) == 0 {
			if pkt, getErr := u.snmpRepository.Get(workCtx, []string{driver.OIDSysDescr}); getErr == nil && pkt != nil && len(pkt.Variables) > 0 {
				if descr := driver.PDUString(pkt.Variables[0].Value); descr != "" {
					role := cardRole(descr)
					if role == "other" {
						vLower := strings.ToLower(u.drv.Vendor())
						switch {
						case strings.Contains(vLower, "gpon"), vLower == config.VendorZTEC600:
							role = "gpon"
						case strings.Contains(vLower, "epon"), vLower == config.VendorHiOSO:
							role = "epon"
						}
					}
					out.Cards = append(out.Cards, model.UplinkCard{
						EntIndex: 1,
						Slot:     1,
						Type:     descr,
						Role:     role,
					})
				}
			}
		}
		return out, nil
	})
	if sgErr != nil {
		err = sgErr
		return nil, err
	}
	return result.(*model.UplinkTopology), nil
}

func (u *driverUsecase) PreWarmCache(ctx context.Context) {
	logger.Info("driver_cache_prewarm_starting", zap.String("vendor", u.drv.Vendor()), zap.String("olt_id", u.oltID))
	start := time.Now()
	total, errs := 0, 0
	for key := range u.cfg.BoardPonMap {
		if ctx.Err() != nil {
			return
		}
		if _, err := u.GetByBoardIDAndPonID(ctx, key.BoardID, key.PonID); err != nil {
			errs++
		} else {
			total++
		}
		if ctx.Err() != nil {
			return
		}
		_, _ = u.GetOnuIDAndSerialNumber(ctx, key.BoardID, key.PonID)
	}
	logger.Info("driver_cache_prewarm_completed",
		zap.String("vendor", u.drv.Vendor()),
		zap.String("olt_id", u.oltID),
		zap.Int("success", total),
		zap.Int("errors", errs),
		zap.Int64("duration_ms", time.Since(start).Milliseconds()),
	)
}

func buildEmptyOnuIDList(boardID, ponID, maxOnu int, occupied []int) []model.OnuID {
	used := make(map[int]bool, len(occupied))
	for _, id := range occupied {
		used[id] = true
	}
	empty := make([]model.OnuID, 0, maxOnu)
	for i := 1; i <= maxOnu; i++ {
		if !used[i] {
			empty = append(empty, model.OnuID{Board: boardID, PON: ponID, ID: i})
		}
	}
	return empty
}
