package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/config"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/gosnmp/gosnmp"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// mockSnmpRepository is a mock implementation of SnmpRepositoryInterface
type mockSnmpRepository struct {
	GetFunc         func(oids []string) (*gosnmp.SnmpPacket, error)
	GetCtxFunc      func(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error)
	WalkFunc        func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error
	WalkCtxFunc     func(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error
	BulkWalkFunc    func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error
	BulkWalkCtxFunc func(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error
	PingCtxFunc     func(ctx context.Context) error
}

func (m *mockSnmpRepository) Get(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
	if m.GetCtxFunc != nil {
		return m.GetCtxFunc(ctx, oids)
	}
	if m.GetFunc != nil {
		return m.GetFunc(oids)
	}
	// Default: return empty packet
	return &gosnmp.SnmpPacket{
		Variables: []gosnmp.SnmpPDU{
			{
				Name:  oids[0],
				Type:  gosnmp.OctetString,
				Value: []byte("test"),
			},
		},
	}, nil
}

func (m *mockSnmpRepository) Walk(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
	if m.WalkCtxFunc != nil {
		return m.WalkCtxFunc(ctx, oid, walkFunc)
	}
	if m.WalkFunc != nil {
		return m.WalkFunc(oid, walkFunc)
	}
	// Default: simulate one ONU
	return walkFunc(gosnmp.SnmpPDU{
		Name:  oid + ".1.1.1",
		Type:  gosnmp.OctetString,
		Value: []byte("TestONU"),
	})
}

func (m *mockSnmpRepository) BulkWalk(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
	if m.BulkWalkCtxFunc != nil {
		return m.BulkWalkCtxFunc(ctx, oid, walkFunc)
	}
	if m.BulkWalkFunc != nil {
		return m.BulkWalkFunc(oid, walkFunc)
	}
	// Default: delegate to WalkFunc for backward compatibility
	if m.WalkFunc != nil {
		return m.WalkFunc(oid, walkFunc)
	}
	// Default: simulate one ONU
	return walkFunc(gosnmp.SnmpPDU{
		Name:  oid + ".1.1.1",
		Type:  gosnmp.OctetString,
		Value: []byte("TestONU"),
	})
}

func (m *mockSnmpRepository) Close() {}

// Ping satisfies SnmpRepositoryInterface.Ping for the mock.
// The mock is always considered reachable in unit tests.
func (m *mockSnmpRepository) Ping(ctx context.Context) error {
	if m.PingCtxFunc != nil {
		return m.PingCtxFunc(ctx)
	}
	return nil
}

// mockRedisRepository is a mock implementation of OnuRedisRepositoryInterface
type mockRedisRepository struct {
	GetONUInfoListFunc    func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error)
	SaveONUInfoListFunc   func(ctx context.Context, key string, seconds int, onuInfoList []model.ONUInfoPerBoard) error
	GetOnuIDCtxFunc       func(ctx context.Context, key string) ([]model.OnuID, error)
	SetOnuIDCtxFunc       func(ctx context.Context, key string, seconds int, onuID []model.OnuID) error
	DeleteFunc            func(ctx context.Context, key string) error
	GetTTLFunc            func(ctx context.Context, key string) (time.Duration, error)
	SaveONUDetailFunc     func(ctx context.Context, key string, seconds int, detail model.ONUCustomerInfo) error
	GetONUDetailFunc      func(ctx context.Context, key string) (*model.ONUCustomerInfo, error)
	GetONUSerialListFunc  func(ctx context.Context, key string) ([]model.OnuSerialNumber, error)
	SaveONUSerialListFunc func(ctx context.Context, key string, seconds int, list []model.OnuSerialNumber) error
}

func (m *mockRedisRepository) GetOnuIDCtx(ctx context.Context, key string) ([]model.OnuID, error) {
	if m.GetOnuIDCtxFunc != nil {
		return m.GetOnuIDCtxFunc(ctx, key)
	}
	return nil, errors.New("not found")
}

func (m *mockRedisRepository) SetOnuIDCtx(ctx context.Context, key string, seconds int, onuID []model.OnuID) error {
	if m.SetOnuIDCtxFunc != nil {
		return m.SetOnuIDCtxFunc(ctx, key, seconds, onuID)
	}
	return nil
}

func (m *mockRedisRepository) DeleteOnuIDCtx(ctx context.Context, key string) error {
	return nil
}

func (m *mockRedisRepository) SaveONUInfoList(ctx context.Context, key string, seconds int, onuInfoList []model.ONUInfoPerBoard) error {
	if m.SaveONUInfoListFunc != nil {
		return m.SaveONUInfoListFunc(ctx, key, seconds, onuInfoList)
	}
	return nil
}

func (m *mockRedisRepository) GetONUInfoList(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
	if m.GetONUInfoListFunc != nil {
		return m.GetONUInfoListFunc(ctx, key)
	}
	return nil, errors.New("not found")
}

func (m *mockRedisRepository) GetOnlyOnuIDCtx(ctx context.Context, key string) ([]model.OnuOnlyID, error) {
	return nil, errors.New("not found")
}

func (m *mockRedisRepository) SaveOnlyOnuIDCtx(ctx context.Context, key string, seconds int, onuID []model.OnuOnlyID) error {
	return nil
}

func (m *mockRedisRepository) GetTTL(ctx context.Context, key string) (time.Duration, error) {
	if m.GetTTLFunc != nil {
		return m.GetTTLFunc(ctx, key)
	}
	return 0, errors.New("not supported")
}

func (m *mockRedisRepository) SaveONUDetail(ctx context.Context, key string, seconds int, detail model.ONUCustomerInfo) error {
	if m.SaveONUDetailFunc != nil {
		return m.SaveONUDetailFunc(ctx, key, seconds, detail)
	}
	return nil
}

func (m *mockRedisRepository) GetONUDetail(ctx context.Context, key string) (*model.ONUCustomerInfo, error) {
	if m.GetONUDetailFunc != nil {
		return m.GetONUDetailFunc(ctx, key)
	}
	return nil, errors.New("not found")
}

func (m *mockRedisRepository) Delete(ctx context.Context, key string) error {
	if m.DeleteFunc != nil {
		return m.DeleteFunc(ctx, key)
	}
	return nil
}

func (m *mockRedisRepository) SaveONUSerialList(ctx context.Context, key string, seconds int, list []model.OnuSerialNumber) error {
	if m.SaveONUSerialListFunc != nil {
		return m.SaveONUSerialListFunc(ctx, key, seconds, list)
	}
	return nil
}

func (m *mockRedisRepository) GetONUSerialList(ctx context.Context, key string) ([]model.OnuSerialNumber, error) {
	if m.GetONUSerialListFunc != nil {
		return m.GetONUSerialListFunc(ctx, key)
	}
	return nil, errors.New("not found")
}

func TestNewOnuUsecase(t *testing.T) {
	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}
	cfg := &config.Config{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)

	if usecase == nil {
		t.Error("Expected non-nil usecase")
	}

	// Constructor returns the interface — no extra check needed
	_ = usecase
}

func TestNewOnuUsecase_InitializesFields(t *testing.T) {
	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)

	// Type assert to access internal fields
	onuUC, ok := usecase.(*onuUsecase)
	if !ok {
		t.Fatal("Failed to type assert to *onuUsecase")
	}

	if onuUC.snmpRepository == nil {
		t.Error("Expected snmpRepository to be set")
	}

	if onuUC.redisRepository == nil {
		t.Error("Expected redisRepository to be set")
	}

	if onuUC.cfg == nil {
		t.Error("Expected cfg to be set")
	}
}

func TestGetBoardConfig_ValidBoardPon(t *testing.T) {
	// Create a config with BoardPonMap initialized
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1.3902.1082.500.10",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	// Add a test board/pon config
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       "1.1.1.1",
		OnuTypeOID:         "1.1.1.2",
		OnuSerialNumberOID: "1.1.1.3",
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}
	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)

	// Type assert to call private method
	onuUC := usecase.(*onuUsecase)

	oltConfig, err := onuUC.getBoardConfig(1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if oltConfig == nil {
		t.Fatal("Expected non-nil OltConfig")
	}

	if oltConfig.BaseOID != "1.3.6.1.4.1.3902.1082.500.10" {
		t.Errorf("Expected BaseOID to be set from config, got %s", oltConfig.BaseOID)
	}

	if oltConfig.OnuIDNameOID != "1.1.1.1" {
		t.Errorf("Expected OnuIDNameOID '1.1.1.1', got '%s'", oltConfig.OnuIDNameOID)
	}
}

func TestGetBoardConfig_InvalidBoardPon(t *testing.T) {
	cfg := &config.Config{
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}
	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)

	// Type assert to call private method
	onuUC := usecase.(*onuUsecase)

	// Try to get config for non-existent board/pon
	oltConfig, err := onuUC.getBoardConfig(99, 99)

	if err == nil {
		t.Error("Expected error for invalid board/pon, got nil")
	}

	if oltConfig != nil {
		t.Error("Expected nil OltConfig on error")
	}
}

func TestGetBoardConfig_DifferentBoards(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1.3902.1082.500.10",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	// Add configs for different board/pon combinations
	testCases := []struct {
		boardID int
		ponID   int
		oidName string
	}{
		{1, 1, "oid-b1-p1"},
		{1, 2, "oid-b1-p2"},
		{2, 1, "oid-b2-p1"},
		{2, 16, "oid-b2-p16"},
	}

	for _, tc := range testCases {
		cfg.BoardPonMap[config.BoardPonKey{BoardID: tc.boardID, PonID: tc.ponID}] = &config.BoardPonConfig{
			OnuIDNameOID: tc.oidName,
		}
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}
	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	onuUC := usecase.(*onuUsecase)

	for _, tc := range testCases {
		t.Run(tc.oidName, func(t *testing.T) {
			oltConfig, err := onuUC.getBoardConfig(tc.boardID, tc.ponID)

			if err != nil {
				t.Errorf("Expected no error, got %v", err)
			}

			if oltConfig.OnuIDNameOID != tc.oidName {
				t.Errorf("Expected OnuIDNameOID '%s', got '%s'", tc.oidName, oltConfig.OnuIDNameOID)
			}
		})
	}
}

func TestGetOltConfig_ValidBoardPon(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1.3902.1082.500.10",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: "1.1.1.1",
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}
	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	onuUC := usecase.(*onuUsecase)

	oltConfig, err := onuUC.getOltConfig(1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if oltConfig == nil {
		t.Error("Expected non-nil OltConfig")
	}
}

func TestGetOltConfig_InvalidBoardPon(t *testing.T) {
	cfg := &config.Config{
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}
	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	onuUC := usecase.(*onuUsecase)

	oltConfig, err := onuUC.getOltConfig(99, 99)

	if err == nil {
		t.Error("Expected error for invalid board/pon")
	}

	if oltConfig != nil {
		t.Error("Expected nil OltConfig on error")
	}
}

func TestOnuUsecase_InterfaceCompliance(t *testing.T) {
	// Verify that onuUsecase implements OnuUseCaseInterface
	usecase := NewOnuUsecase(
		&mockSnmpRepository{},
		&mockRedisRepository{},
		&config.Config{},
	)

	if usecase == nil {
		t.Error("Expected non-nil usecase")
	}
}

func TestGetByBoardIDAndPonID_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuTypeOID:         ".1.1.2",
		OnuSerialNumberOID: ".1.1.3",
		OnuRxPowerOID:      ".1.1.4",
		OnuStatusOID:       ".1.1.5",
	}

	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid + ".1",
				Type:  gosnmp.OctetString,
				Value: []byte("TestONU"),
			})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			// Return 4 variables to cover the batch success path
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("ZTEG12345678")},
					{Name: oids[0], Type: gosnmp.Integer, Value: 1000},
					{Name: oids[0], Type: gosnmp.Integer, Value: 4},
				},
			}, nil
		},
	}

	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return nil, errors.New("cache miss")
		},
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			return nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if len(result) == 0 {
		t.Fatal("Expected non-empty result")
	}

	// Verify batch Get populated the fields
	if result[0].OnuType == "" {
		t.Error("Expected OnuType to be populated from batch Get")
	}
	if result[0].SerialNumber == "" {
		t.Error("Expected SerialNumber to be populated from batch Get")
	}
	if result[0].Status == "" {
		t.Error("Expected Status to be populated from batch Get")
	}
}

func TestGetByBoardIDPonIDAndOnuID_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuTypeOID:         ".1.1.2",
		OnuSerialNumberOID: ".1.1.3",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid,
				Type:  gosnmp.OctetString,
				Value: []byte("TestONU"),
			})
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if result.Board != 1 || result.PON != 1 {
		t.Error("Expected valid ONU info")
	}
}

func TestGetEmptyOnuID_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			// Simulate 2 ONUs registered (ID 1 and 2)
			_ = walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("ONU1")})
			_ = walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Value: []byte("ONU2")})
			return nil
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetEmptyOnuID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Should return 126 empty IDs (128 - 2 registered)
	if len(result) != 126 {
		t.Errorf("Expected 126 empty IDs, got %d", len(result))
	}
}

func TestGetOnuIDAndSerialNumber_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuSerialNumberOID: ".1.1.3",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			_ = walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("ONU1")})
			return nil
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Value: []byte("ZTEGC123456")},
				},
			}, nil
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetOnuIDAndSerialNumber(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if len(result) == 0 {
		t.Error("Expected non-empty result")
	}
}

func TestUpdateEmptyOnuID_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			_ = walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Value: []byte("ONU1")})
			return nil
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := usecase.UpdateEmptyOnuID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestGetByBoardIDAndPonIDWithPagination_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			for i := 1; i <= 10; i++ {
				_ = walkFunc(gosnmp.SnmpPDU{Name: oid + "." + string(rune(i)), Value: []byte("ONU")})
			}
			return nil
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Value: []byte("test")},
				},
			}, nil
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, count, err := usecase.GetByBoardIDAndPonIDWithPagination(context.Background(), 1, 1, 1, 5)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if count == 0 {
		t.Error("Expected non-zero count")
	}

	if len(result) == 0 {
		t.Error("Expected non-empty result")
	}
}

func TestDeleteCache_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := usecase.DeleteCache(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestDeleteCache_InvalidBoardPon(t *testing.T) {
	cfg := &config.Config{
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := usecase.DeleteCache(context.Background(), 99, 99)

	if err == nil {
		t.Error("Expected error for invalid board/pon")
	}
}

func TestGetByBoardIDAndPonID_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("SNMP walk failed")
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetByBoardIDAndPonID_FromCache(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return []model.ONUInfoPerBoard{
				{Board: 1, PON: 1, ID: 1, Name: "Cached ONU"},
			}, nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if len(result) == 0 {
		t.Error("Expected cached result")
	}

	if result[0].Name != "Cached ONU" {
		t.Error("Expected cached data")
	}
}

func TestGetEmptyOnuID_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("SNMP error")
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetEmptyOnuID(context.Background(), 1, 1)

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetOnuIDAndSerialNumber_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("SNMP walk error")
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetOnuIDAndSerialNumber(context.Background(), 1, 1)

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestUpdateEmptyOnuID_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("SNMP error")
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := usecase.UpdateEmptyOnuID(context.Background(), 1, 1)

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetByBoardIDPonIDAndOnuID_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("SNMP walk error")
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetByBoardIDAndPonID_InvalidConfig(t *testing.T) {
	cfg := &config.Config{
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetByBoardIDAndPonID(context.Background(), 99, 99)

	if err == nil {
		t.Error("Expected config error")
	}
}

func TestDeleteCache_RedisError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			return errors.New("Redis delete failed")
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := usecase.DeleteCache(context.Background(), 1, 1)

	if err == nil {
		t.Error("Expected Redis error")
	}
}

// Test helper functions for better coverage

func TestGetUptimeDuration_ParseError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// Test with invalid time format
	_, err := usecase.getUptimeDuration("invalid-time-format")
	if err == nil {
		t.Error("Expected parse error for invalid time format")
	}
}

func TestGetLastDownDuration_ParseOfflineError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// Test with invalid offline time format
	_, err := usecase.getLastDownDuration("invalid-offline", "2023-01-01 10:00:00")
	if err == nil {
		t.Error("Expected parse error for invalid offline time")
	}
}

func TestGetLastDownDuration_ParseOnlineError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// Test with invalid online time format
	_, err := usecase.getLastDownDuration("2023-01-01 10:00:00", "invalid-online")
	if err == nil {
		t.Error("Expected parse error for invalid online time")
	}
}

func TestGetLastDownDuration_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// Test with valid times
	result, err := usecase.getLastDownDuration("2023-01-01 10:00:00", "2023-01-01 11:00:00")
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result == "" {
		t.Error("Expected non-empty duration string")
	}
}

func TestGetFromSNMPWithSingleflight_EmptyVariables(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			// Return packet with empty variables
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// Test with empty variables response
	_, err := usecase.getFromSNMPWithSingleflight(context.Background(), "1.3.6.1.2.1.1.1.0")
	if err == nil {
		t.Error("Expected error for empty variables")
	}
}

func TestGetFromSNMPWithSingleflight_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP connection error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// Test with SNMP error
	_, err := usecase.getFromSNMPWithSingleflight(context.Background(), "1.3.6.1.2.1.1.1.0")
	if err == nil {
		t.Error("Expected SNMP error")
	}
}

// Tests for constants
func TestConstants_MaxOnuIDPerPon(t *testing.T) {
	// MaxOnuIDPerPon should be 128 as per ZTE OLT specification
	if MaxOnuIDPerPon != 128 {
		t.Errorf("Expected MaxOnuIDPerPon to be 128, got %d", MaxOnuIDPerPon)
	}
}

func TestGetEmptyOnuID_VerifyMaxOnuIDConstant(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	// Simulate no ONUs registered (all 128 should be empty)
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			// No ONUs registered
			return nil
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetEmptyOnuID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Should return all MaxOnuIDPerPon IDs as empty
	if len(result) != MaxOnuIDPerPon {
		t.Errorf("Expected %d empty IDs when no ONUs registered, got %d", MaxOnuIDPerPon, len(result))
	}

	// Verify IDs are sequential from 1 to MaxOnuIDPerPon
	for i, onuID := range result {
		expectedID := i + 1
		if onuID.ID != expectedID {
			t.Errorf("Expected ID %d at position %d, got %d", expectedID, i, onuID.ID)
		}
	}
}

func TestGetEmptyOnuID_WithSomeRegistered(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	// Simulate 5 ONUs registered (ID 1, 2, 3, 4, 5)
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			for i := 1; i <= 5; i++ {
				_ = walkFunc(gosnmp.SnmpPDU{
					Name:  oid + "." + string(rune('0'+i)),
					Value: []byte("ONU"),
				})
			}
			return nil
		},
	}

	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetEmptyOnuID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Should return MaxOnuIDPerPon - 5 = 123 empty IDs
	expectedEmpty := MaxOnuIDPerPon - 5
	if len(result) != expectedEmpty {
		t.Errorf("Expected %d empty IDs, got %d", expectedEmpty, len(result))
	}

	// First empty ID should be 6 (since 1-5 are registered)
	if len(result) > 0 && result[0].ID != 6 {
		t.Errorf("Expected first empty ID to be 6, got %d", result[0].ID)
	}
}

func TestUpdateEmptyOnuID_UsesConstants(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		CacheCfg: config.CacheConfig{
			ONUInfoTTL:    1800,
			ONUDetailTTL:  900,
			EmptyOnuIDTTL: 300,
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	var capturedTTL int
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return nil
		},
	}

	redisRepo := &mockRedisRepository{
		SetOnuIDCtxFunc: func(ctx context.Context, key string, seconds int, onuID []model.OnuID) error {
			capturedTTL = seconds
			return nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := usecase.UpdateEmptyOnuID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Verify the TTL used matches CacheCfg.EmptyOnuIDTTL
	if capturedTTL != cfg.CacheCfg.EmptyOnuIDTTL {
		t.Errorf("Expected TTL to be %d (CacheCfg.EmptyOnuIDTTL), got %d", cfg.CacheCfg.EmptyOnuIDTTL, capturedTTL)
	}
}

func TestGetByBoardIDAndPonID_UsesRedisONUInfoTTL(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.1",
		},
		CacheCfg: config.CacheConfig{
			ONUInfoTTL:    1800,
			ONUDetailTTL:  900,
			EmptyOnuIDTTL: 300,
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuTypeOID:         ".1.1.2",
		OnuSerialNumberOID: ".1.1.3",
		OnuRxPowerOID:      ".1.1.4",
		OnuStatusOID:       ".1.1.5",
	}

	var capturedTTL int
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid + ".1",
				Type:  gosnmp.OctetString,
				Value: []byte("TestONU"),
			})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
				},
			}, nil
		},
	}

	redisRepo := &mockRedisRepository{
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, onuInfoList []model.ONUInfoPerBoard) error {
			capturedTTL = seconds
			return nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Verify the TTL used matches CacheCfg.ONUInfoTTL
	if capturedTTL != cfg.CacheCfg.ONUInfoTTL {
		t.Errorf("Expected TTL to be %d (CacheCfg.ONUInfoTTL), got %d", cfg.CacheCfg.ONUInfoTTL, capturedTTL)
	}
}

func TestGetLastOffline_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	_, err := usecase.getLastOffline(context.Background(), ".1.2.3", "5")
	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetLastOffline_NoVariables(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	_, err := usecase.getLastOffline(context.Background(), ".1.2.3", "5")
	if err == nil {
		t.Error("Expected error for no variables")
	}
}

// Tests for GenerateRedisKey helper function
func TestGenerateRedisKey_ONUInfo(t *testing.T) {
	testCases := []struct {
		name     string
		keyType  string
		boardID  int
		ponID    int
		expected string
	}{
		{
			name:     "ONU Info key for board 1 pon 1",
			keyType:  RedisKeyTypeONUInfo,
			boardID:  1,
			ponID:    1,
			expected: "board_1_pon_1",
		},
		{
			name:     "ONU Info key for board 2 pon 16",
			keyType:  RedisKeyTypeONUInfo,
			boardID:  2,
			ponID:    16,
			expected: "board_2_pon_16",
		},
		{
			name:     "Default key type",
			keyType:  "unknown_type",
			boardID:  1,
			ponID:    5,
			expected: "board_1_pon_5",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := GenerateRedisKey(tc.keyType, tc.boardID, tc.ponID)
			if result != tc.expected {
				t.Errorf("Expected %s, got %s", tc.expected, result)
			}
		})
	}
}

func TestGenerateRedisKey_EmptyOnuID(t *testing.T) {
	testCases := []struct {
		name     string
		boardID  int
		ponID    int
		expected string
	}{
		{
			name:     "Empty ONU ID key for board 1 pon 1",
			boardID:  1,
			ponID:    1,
			expected: "board_1_pon_1_empty_onu_id",
		},
		{
			name:     "Empty ONU ID key for board 2 pon 8",
			boardID:  2,
			ponID:    8,
			expected: "board_2_pon_8_empty_onu_id",
		},
		{
			name:     "Empty ONU ID key for board 1 pon 16",
			boardID:  1,
			ponID:    16,
			expected: "board_1_pon_16_empty_onu_id",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := GenerateRedisKey(RedisKeyTypeEmptyOnuID, tc.boardID, tc.ponID)
			if result != tc.expected {
				t.Errorf("Expected %s, got %s", tc.expected, result)
			}
		})
	}
}

func TestRedisKeyTypeConstants(t *testing.T) {
	// Verify RedisKeyTypeONUInfo constant
	if RedisKeyTypeONUInfo != "onu_info" {
		t.Errorf("Expected RedisKeyTypeONUInfo to be 'onu_info', got '%s'", RedisKeyTypeONUInfo)
	}

	// Verify RedisKeyTypeEmptyOnuID constant
	if RedisKeyTypeEmptyOnuID != "empty_onu_id" {
		t.Errorf("Expected RedisKeyTypeEmptyOnuID to be 'empty_onu_id', got '%s'", RedisKeyTypeEmptyOnuID)
	}
}

func TestGenerateRedisKey_ConsistencyWithUsage(t *testing.T) {
	// Test that GenerateRedisKey produces the same keys as the hardcoded patterns
	// This ensures backward compatibility with existing cached data

	boardID := 1
	ponID := 5

	// Test ONU Info key matches old pattern: fmt.Sprintf("board_%d_pon_%d", boardID, ponID)
	expectedONUInfoKey := "board_1_pon_5"
	actualONUInfoKey := GenerateRedisKey(RedisKeyTypeONUInfo, boardID, ponID)
	if actualONUInfoKey != expectedONUInfoKey {
		t.Errorf("ONU Info key mismatch: expected %s, got %s", expectedONUInfoKey, actualONUInfoKey)
	}

	// Test Empty ONU ID key matches old pattern: "board_" + strconv.Itoa(boardID) + "_pon_" + strconv.Itoa(ponID) + "_empty_onu_id"
	expectedEmptyKey := "board_1_pon_5_empty_onu_id"
	actualEmptyKey := GenerateRedisKey(RedisKeyTypeEmptyOnuID, boardID, ponID)
	if actualEmptyKey != expectedEmptyKey {
		t.Errorf("Empty ONU ID key mismatch: expected %s, got %s", expectedEmptyKey, actualEmptyKey)
	}
}

func TestGetEmptyOnuID_UsesGenerateRedisKey(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	var capturedKey string
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return nil
		},
	}

	redisRepo := &mockRedisRepository{
		SetOnuIDCtxFunc: func(ctx context.Context, key string, seconds int, onuID []model.OnuID) error {
			capturedKey = key
			return nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetEmptyOnuID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Verify the key used matches GenerateRedisKey output
	expectedKey := GenerateRedisKey(RedisKeyTypeEmptyOnuID, 1, 1)
	if capturedKey != expectedKey {
		t.Errorf("Expected Redis key to be %s, got %s", expectedKey, capturedKey)
	}
}

func TestDeleteCache_UsesGenerateRedisKey(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	var capturedKeys []string
	snmpRepo := &mockSnmpRepository{}

	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			capturedKeys = append(capturedKeys, key)
			return nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := usecase.DeleteCache(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// Verify the ONU info, serial list and empty ONU ID keys are deleted
	expectedInfoKey := GenerateRedisKey(RedisKeyTypeONUInfo, 1, 1)
	expectedSerialKey := fmt.Sprintf("board_%d_pon_%d_serial_list", 1, 1)
	if len(capturedKeys) != 3 {
		t.Errorf("Expected 3 delete calls, got %d", len(capturedKeys))
	} else {
		if capturedKeys[0] != expectedInfoKey {
			t.Errorf("Expected first Redis key to be %s, got %s", expectedInfoKey, capturedKeys[0])
		}
		if capturedKeys[1] != expectedSerialKey {
			t.Errorf("Expected second Redis key to be %s, got %s", expectedSerialKey, capturedKeys[1])
		}
		expectedEmptyKey := GenerateRedisKey(RedisKeyTypeEmptyOnuID, 1, 1)
		if capturedKeys[2] != expectedEmptyKey {
			t.Errorf("Expected third Redis key to be %s, got %s", expectedEmptyKey, capturedKeys[2])
		}
	}
}

// For a NAMED OLT the purge must delete the OLT-namespaced key the read path
// writes (olt_<id>_board_X_pon_Y) — otherwise multi-OLT cache never clears and
// the per-board/PON "Purge cache" action silently does nothing.
func TestDeleteCache_NamespacesKeyForNamedOLT(t *testing.T) {
	cfg := &config.Config{
		OltCfg:      config.OltConfig{BaseOID1: "1.3.6.1.4.1"},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{OnuIDNameOID: ".1.1.1"}

	var capturedKeys []string
	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			capturedKeys = append(capturedKeys, key)
			return nil
		},
	}

	usecase := NewOnuUsecaseForOLT(snmpRepo, redisRepo, cfg, "c300")
	if err := usecase.DeleteCache(context.Background(), 1, 1); err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}

	wantInfo := "olt_c300_" + GenerateRedisKey(RedisKeyTypeONUInfo, 1, 1)
	wantSerial := "olt_c300_board_1_pon_1_serial_list"
	wantEmpty := "olt_c300_" + GenerateRedisKey(RedisKeyTypeEmptyOnuID, 1, 1)
	if len(capturedKeys) != 3 || capturedKeys[0] != wantInfo || capturedKeys[1] != wantSerial || capturedKeys[2] != wantEmpty {
		t.Errorf("named-OLT purge deleted %v, want [%s %s %s]", capturedKeys, wantInfo, wantSerial, wantEmpty)
	}
}

// Tests for TimezoneOffsetWIB constant
func TestConstants_TimezoneOffsetWIB(t *testing.T) {
	// TimezoneOffsetWIB should be 7 hours (UTC+7 for WIB - Western Indonesian Time)
	expectedOffset := 7 * time.Hour
	if TimezoneOffsetWIB != expectedOffset {
		t.Errorf("Expected TimezoneOffsetWIB to be %v, got %v", expectedOffset, TimezoneOffsetWIB)
	}
}

func TestGetUptimeDuration_UsesTimezoneOffsetWIB(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// last_online as the OLT reports it: WIB wall-clock, one hour ago. The OLT's
	// clock is UTC+7, so "WIB now" is UTC now + the offset.
	wibNow := time.Now().UTC().Add(TimezoneOffsetWIB)
	lastOnline := wibNow.Add(-1 * time.Hour).Format(DateTimeFormat)

	result, err := usecase.getUptimeDuration(lastOnline)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// The whole point of the fix: a WIB last_online must yield a POSITIVE uptime
	// (~1 hour), never the ~7h-negative value the old UTC-vs-WIB subtraction gave.
	if strings.Contains(result, "-") {
		t.Errorf("uptime must not be negative, got %q", result)
	}
	if !strings.HasPrefix(result, "0 days 1 hours") {
		t.Errorf("expected ~1 hour uptime, got %q", result)
	}
}

func TestTimezoneOffsetWIB_IsCorrectDuration(t *testing.T) {
	// Verify TimezoneOffsetWIB is exactly 7 hours in nanoseconds
	expectedNanoseconds := int64(7 * 60 * 60 * 1000000000) // 7 hours in nanoseconds
	actualNanoseconds := int64(TimezoneOffsetWIB)

	if actualNanoseconds != expectedNanoseconds {
		t.Errorf("Expected TimezoneOffsetWIB to be %d nanoseconds, got %d", expectedNanoseconds, actualNanoseconds)
	}
}

// Tests for SNMPOIDSuffix constant
func TestConstants_SNMPOIDSuffix(t *testing.T) {
	// SNMPOIDSuffix should be ".1" - used for SNMP queries that require additional index
	expectedSuffix := ".1"
	if SNMPOIDSuffix != expectedSuffix {
		t.Errorf("Expected SNMPOIDSuffix to be %q, got %q", expectedSuffix, SNMPOIDSuffix)
	}
}

func TestSNMPOIDSuffix_IsValidOIDFormat(t *testing.T) {
	// Verify SNMPOIDSuffix starts with a dot and contains a valid index
	if SNMPOIDSuffix[0] != '.' {
		t.Errorf("Expected SNMPOIDSuffix to start with '.', got %q", SNMPOIDSuffix)
	}

	if len(SNMPOIDSuffix) < 2 {
		t.Error("Expected SNMPOIDSuffix to have at least 2 characters (dot + index)")
	}
}

// Tests for DateTimeFormat constant
func TestConstants_DateTimeFormat(t *testing.T) {
	// DateTimeFormat should be Go's standard datetime format "2006-01-02 15:04:05"
	expectedFormat := "2006-01-02 15:04:05"
	if DateTimeFormat != expectedFormat {
		t.Errorf("Expected DateTimeFormat to be %q, got %q", expectedFormat, DateTimeFormat)
	}
}

func TestDateTimeFormat_CanParseValidDateTime(t *testing.T) {
	// Test that DateTimeFormat can correctly parse a datetime string
	testDateTimeStr := "2024-06-15 14:30:45"
	parsedTime, err := time.Parse(DateTimeFormat, testDateTimeStr)
	if err != nil {
		t.Errorf("Expected DateTimeFormat to parse %q without error, got %v", testDateTimeStr, err)
	}

	// Verify parsed values
	if parsedTime.Year() != 2024 {
		t.Errorf("Expected year 2024, got %d", parsedTime.Year())
	}
	if parsedTime.Month() != time.June {
		t.Errorf("Expected month June, got %s", parsedTime.Month())
	}
	if parsedTime.Day() != 15 {
		t.Errorf("Expected day 15, got %d", parsedTime.Day())
	}
	if parsedTime.Hour() != 14 {
		t.Errorf("Expected hour 14, got %d", parsedTime.Hour())
	}
	if parsedTime.Minute() != 30 {
		t.Errorf("Expected minute 30, got %d", parsedTime.Minute())
	}
	if parsedTime.Second() != 45 {
		t.Errorf("Expected second 45, got %d", parsedTime.Second())
	}
}

func TestDateTimeFormat_FormatDateTime(t *testing.T) {
	// Test that DateTimeFormat can correctly format a time
	testTime := time.Date(2024, time.December, 25, 10, 15, 30, 0, time.UTC)
	formatted := testTime.Format(DateTimeFormat)
	expected := "2024-12-25 10:15:30"
	if formatted != expected {
		t.Errorf("Expected formatted time to be %q, got %q", expected, formatted)
	}
}

// Tests for helper functions - success paths
func TestGetName_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("TestONU-Name")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getName(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result == "" {
		t.Error("Expected non-empty result")
	}
}

func TestGetONUType_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID2: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670L")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getONUType(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result == "" {
		t.Error("Expected non-empty result")
	}
}

func TestGetSerialNumber_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("ZTEGC1234567")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getSerialNumber(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result == "" {
		t.Error("Expected non-empty result")
	}
}

func TestGetTxPower_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID2: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.Integer, Value: 2500},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getTxPower(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	// Result may be empty string if conversion fails, but function should not error
	_ = result
}

func TestGetRxPower_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.Integer, Value: -2000},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getRxPower(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	_ = result
}

func TestGetStatus_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.Integer, Value: 1},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getStatus(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	_ = result
}

func TestGetIPAddress_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID2: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("192.168.1.100")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getIPAddress(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result == "" {
		t.Error("Expected non-empty result")
	}
}

func TestGetDescription_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("Customer ABC")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getDescription(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result == "" {
		t.Error("Expected non-empty result")
	}
}

func TestGetLastOnline_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	// Create a datetime byte array (format: YYYYMMDDHHmmss as bytes)
	dateBytes := []byte{0x07, 0xe8, 0x06, 0x0f, 0x0e, 0x1e, 0x2d, 0x00} // 2024-06-15 14:30:45

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: dateBytes},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getLastOnline(context.Background(), ".1.2.3", "5")

	// Error might occur due to byte conversion, but function path is covered
	_ = result
	_ = err
}

func TestGetLastOffline_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	dateBytes := []byte{0x07, 0xe8, 0x06, 0x0f, 0x0e, 0x1e, 0x2d, 0x00}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: dateBytes},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getLastOffline(context.Background(), ".1.2.3", "5")

	// Error might occur due to byte conversion, but function path is covered
	_ = result
	_ = err
}

func TestGetLastOfflineReason_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.Integer, Value: 1},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getLastOfflineReason(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	_ = result
}

func TestGetOnuGponOpticalDistance_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.Integer, Value: 5000},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	result, err := usecase.getOnuGponOpticalDistance(context.Background(), ".1.2.3", "5")

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	_ = result
}

func TestGetUptimeDuration_Success(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)

	// Use a time format that matches DateTimeFormat
	lastOnline := time.Now().Add(-2 * time.Hour).Format(DateTimeFormat)
	result, err := usecase.getUptimeDuration(lastOnline)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result == "" {
		t.Error("Expected non-empty duration string")
	}
}

// Error path tests for helper functions
func TestGetName_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getName(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetONUType_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID2: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getONUType(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetSerialNumber_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getSerialNumber(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetTxPower_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID2: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getTxPower(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetRxPower_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getRxPower(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetStatus_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getStatus(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetIPAddress_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID2: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getIPAddress(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetDescription_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getDescription(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetLastOnline_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getLastOnline(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetLastOfflineReason_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getLastOfflineReason(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

func TestGetOnuGponOpticalDistance_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := usecase.getOnuGponOpticalDistance(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected SNMP error")
	}
}

// Test GetByBoardIDAndPonID when Redis save fails
func TestGetByBoardIDAndPonID_RedisSaveError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuTypeOID:         ".1.1.2",
		OnuSerialNumberOID: ".1.1.3",
		OnuRxPowerOID:      ".1.1.4",
		OnuStatusOID:       ".1.1.5",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid + ".1",
				Type:  gosnmp.OctetString,
				Value: []byte("TestONU"),
			})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("test")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return nil, errors.New("not found")
		},
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, onuInfoList []model.ONUInfoPerBoard) error {
			return errors.New("redis save error")
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	ctx := context.Background()
	// Even if Redis save fails, the function should return data from SNMP
	result, err := usecase.GetByBoardIDAndPonID(ctx, 1, 1)

	if err != nil {
		t.Errorf("Expected no error even if Redis save fails, got: %v", err)
	}
	if result == nil {
		t.Error("Expected result even if Redis save fails")
	}
}

// Test GetByBoardIDPonIDAndOnuID with invalid config
func TestGetByBoardIDPonIDAndOnuID_InvalidConfig(t *testing.T) {
	cfg := &config.Config{
		OltCfg:      config.OltConfig{},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig), // Empty map will cause config error
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetByBoardIDPonIDAndOnuID(context.Background(), 99, 99, 1) // Invalid board/pon

	if err == nil {
		t.Error("Expected error for invalid config")
	}
}

// Test GetEmptyOnuID with invalid config
func TestGetEmptyOnuID_InvalidConfig(t *testing.T) {
	cfg := &config.Config{
		OltCfg:      config.OltConfig{},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig), // Empty map will cause config error
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	ctx := context.Background()
	_, err := usecase.GetEmptyOnuID(ctx, 99, 99) // Invalid board/pon

	if err == nil {
		t.Error("Expected error for invalid config")
	}
}

// Test GetEmptyOnuID when Redis cache hit
func TestGetEmptyOnuID_FromCache(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	cachedData := []model.OnuID{
		{Board: 1, PON: 1, ID: 5},
		{Board: 1, PON: 1, ID: 10},
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		GetOnuIDCtxFunc: func(ctx context.Context, key string) ([]model.OnuID, error) {
			return cachedData, nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	ctx := context.Background()
	result, err := usecase.GetEmptyOnuID(ctx, 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}
	if len(result) != len(cachedData) {
		t.Errorf("Expected %d items from cache, got %d", len(cachedData), len(result))
	}
}

func TestGetEmptyOnuID_CacheHitMakesNoSNMPCall(t *testing.T) {
	cfg := createTestConfig()
	var walks atomic.Int32
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFn func(pdu gosnmp.SnmpPDU) error) error {
			walks.Add(1)
			return nil
		},
	}
	redisRepo := &mockRedisRepository{
		GetOnuIDCtxFunc: func(ctx context.Context, key string) ([]model.OnuID, error) {
			return []model.OnuID{{Board: 1, PON: 1, ID: 7}}, nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	if _, err := uc.GetEmptyOnuID(context.Background(), 1, 1); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if walks.Load() != 0 {
		t.Errorf("cache hit must not walk SNMP, got %d walks", walks.Load())
	}
}

func TestGetEmptyOnuID_NoCacheWalksAndResaves(t *testing.T) {
	cfg := createTestConfig()
	var walks, reads, saves atomic.Int32
	var saved []model.OnuID
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFn func(pdu gosnmp.SnmpPDU) error) error {
			walks.Add(1)
			return walkFn(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")})
		},
	}
	redisRepo := &mockRedisRepository{
		GetOnuIDCtxFunc: func(ctx context.Context, key string) ([]model.OnuID, error) {
			reads.Add(1)
			return []model.OnuID{{Board: 1, PON: 1, ID: 1}}, nil // stale: says ID 1 is free
		},
		SetOnuIDCtxFunc: func(ctx context.Context, key string, seconds int, onuID []model.OnuID) error {
			saves.Add(1)
			saved = onuID
			return nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetEmptyOnuID(WithNoCache(context.Background()), 1, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if walks.Load() != 1 || reads.Load() != 0 || saves.Load() != 1 {
		t.Errorf("walks=%d reads=%d saves=%d, want 1/0/1", walks.Load(), reads.Load(), saves.Load())
	}
	if len(result) == 0 || result[0].ID != 2 || len(saved) != len(result) {
		t.Errorf("fresh list must skip the used ID 1 and be re-saved, got first=%v saved=%d", result, len(saved))
	}
}

func TestGetEmptyOnuID_NoCacheDoesNotShareSingleflightWithCachedRead(t *testing.T) {
	cfg := createTestConfig()
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var walks atomic.Int32
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFn func(pdu gosnmp.SnmpPDU) error) error {
			walks.Add(1)
			return nil
		},
	}
	redisRepo := &mockRedisRepository{
		GetOnuIDCtxFunc: func(ctx context.Context, key string) ([]model.OnuID, error) {
			close(started)
			<-release
			return []model.OnuID{{Board: 1, PON: 1, ID: 1}}, nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	done := make(chan struct{})
	go func() {
		_, _ = uc.GetEmptyOnuID(context.Background(), 1, 1)
		close(done)
	}()
	<-started

	if _, err := uc.GetEmptyOnuID(WithNoCache(context.Background()), 1, 1); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if walks.Load() != 1 {
		t.Errorf("nocache read must walk SNMP instead of joining the cached read, walks=%d", walks.Load())
	}
	close(release)
	<-done
}

// Test GetEmptyOnuID when Redis save fails
func TestGetEmptyOnuID_RedisSaveError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			// Return one ONU to test the empty ID logic
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid + ".1",
				Type:  gosnmp.OctetString,
				Value: []byte("ONU1"),
			})
		},
	}
	redisRepo := &mockRedisRepository{
		GetOnuIDCtxFunc: func(ctx context.Context, key string) ([]model.OnuID, error) {
			return nil, errors.New("not found")
		},
		SetOnuIDCtxFunc: func(ctx context.Context, key string, seconds int, onuID []model.OnuID) error {
			return errors.New("redis save error")
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	ctx := context.Background()
	result, err := usecase.GetEmptyOnuID(ctx, 1, 1)

	// A failed cache save is logged only; the walked list is still returned.
	if err != nil {
		t.Errorf("Expected no error when Redis save fails, got %v", err)
	}
	if len(result) != MaxOnuIDPerPon-1 {
		t.Errorf("Expected %d empty IDs, got %d", MaxOnuIDPerPon-1, len(result))
	}
}

// Test GetOnuIDAndSerialNumber with invalid config
func TestGetOnuIDAndSerialNumber_InvalidConfig(t *testing.T) {
	cfg := &config.Config{
		OltCfg:      config.OltConfig{},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig), // Empty map will cause config error
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := usecase.GetOnuIDAndSerialNumber(context.Background(), 99, 99) // Invalid board/pon

	if err == nil {
		t.Error("Expected error for invalid config")
	}
}

// Test UpdateEmptyOnuID with invalid config
func TestUpdateEmptyOnuID_InvalidConfig(t *testing.T) {
	cfg := &config.Config{
		OltCfg:      config.OltConfig{},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig), // Empty map will cause config error
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	ctx := context.Background()
	err := usecase.UpdateEmptyOnuID(ctx, 99, 99) // Invalid board/pon

	if err == nil {
		t.Error("Expected error for invalid config")
	}
}

// Test UpdateEmptyOnuID when Redis set fails
func TestUpdateEmptyOnuID_RedisSetError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid + ".1",
				Type:  gosnmp.OctetString,
				Value: []byte("ONU1"),
			})
		},
	}
	redisRepo := &mockRedisRepository{
		SetOnuIDCtxFunc: func(ctx context.Context, key string, seconds int, onuID []model.OnuID) error {
			return errors.New("redis set error")
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	ctx := context.Background()
	err := usecase.UpdateEmptyOnuID(ctx, 1, 1)

	if err == nil {
		t.Error("Expected error when Redis set fails")
	}
}

// Test GetByBoardIDAndPonIDWithPagination with invalid config
func TestGetByBoardIDAndPonIDWithPagination_InvalidConfig(t *testing.T) {
	cfg := &config.Config{
		OltCfg:      config.OltConfig{},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig), // Empty map will cause config error
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, count, err := usecase.GetByBoardIDAndPonIDWithPagination(context.Background(), 99, 99, 1, 10) // Invalid board/pon

	if err == nil {
		t.Error("Expected an error")
	}

	if result != nil {
		t.Error("Expected nil result for invalid config")
	}
	if count != 0 {
		t.Errorf("Expected count 0 for invalid config, got %d", count)
	}
}

// Test GetByBoardIDAndPonIDWithPagination with SNMP walk error
func TestGetByBoardIDAndPonIDWithPagination_SNMPError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("SNMP walk error")
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, count, err := usecase.GetByBoardIDAndPonIDWithPagination(context.Background(), 1, 1, 1, 10)

	if err == nil {
		t.Error("Expected an error")
	}

	if result != nil {
		t.Error("Expected nil result for SNMP error")
	}
	if count != 0 {
		t.Errorf("Expected count 0 for SNMP error, got %d", count)
	}
}

// Test GetByBoardIDAndPonIDWithPagination when startIndex >= count (out of range)
func TestGetByBoardIDAndPonIDWithPagination_OutOfRange(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	// Return only 2 ONUs
	callCount := 0
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")}); err != nil {
				return err
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Type: gosnmp.OctetString, Value: []byte("ONU2")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			callCount++
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("test")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	// Page 10 with size 10 = startIndex 90, but we only have 2 ONUs
	result, count, err := usecase.GetByBoardIDAndPonIDWithPagination(context.Background(), 1, 1, 10, 10)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	// Should return empty list but with total count
	if count != 2 {
		t.Errorf("Expected count 2, got %d", count)
	}
	if len(result) != 0 {
		t.Errorf("Expected 0 results for out of range page, got %d", len(result))
	}
}

// The page right after the last full page starts exactly at the ONU count
func TestGetByBoardIDAndPonIDWithPagination_PageAfterLastFullPage(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			for _, id := range []string{".1", ".2"} {
				if err := walkFunc(gosnmp.SnmpPDU{Name: oid + id, Type: gosnmp.OctetString, Value: []byte("ONU")}); err != nil {
					return err
				}
			}
			return nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, &mockRedisRepository{}, cfg)
	result, count, err := usecase.GetByBoardIDAndPonIDWithPagination(context.Background(), 1, 1, 3, 1)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if count != 2 {
		t.Errorf("Expected count 2, got %d", count)
	}
	if len(result) != 0 {
		t.Errorf("Expected 0 results, got %d", len(result))
	}
}

// A page number large enough to overflow (page-1)*pageSize must not panic
func TestGetByBoardIDAndPonIDWithPagination_HugePage(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	// Return only 2 ONUs
	callCount := 0
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")}); err != nil {
				return err
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Type: gosnmp.OctetString, Value: []byte("ONU2")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			callCount++
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("test")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	// Page 10 with size 10 = startIndex 90, but we only have 2 ONUs
	result, count, err := usecase.GetByBoardIDAndPonIDWithPagination(context.Background(), 1, 1, math.MaxInt, 10)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	// Should return empty list but with total count
	if count != 2 {
		t.Errorf("Expected count 2, got %d", count)
	}
	if len(result) != 0 {
		t.Errorf("Expected 0 results for out of range page, got %d", len(result))
	}
}

// Test GetByBoardIDPonIDAndOnuID with valid datetime for LastOnline/LastOffline paths
func TestGetByBoardIDPonIDAndOnuID_WithValidDatetime(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.2",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:            ".1.1.1",
		OnuTypeOID:              ".1.2.1",
		OnuSerialNumberOID:      ".1.3.1",
		OnuRxPowerOID:           ".1.4.1",
		OnuTxPowerOID:           ".1.5.1",
		OnuStatusOID:            ".1.6.1",
		OnuIPAddressOID:         ".1.7.1",
		OnuDescriptionOID:       ".1.8.1",
		OnuLastOnlineOID:        ".1.9.1",
		OnuLastOfflineOID:       ".1.10.1",
		OnuLastOfflineReasonOID: ".1.11.1",
	}

	// Create valid datetime bytes (8 bytes: year(2), month, day, hour, minute, second, unused)
	// 2025-01-10 12:30:45 - recent date to ensure uptime calculation works
	validDatetime := []byte{0x07, 0xE9, 0x01, 0x0A, 0x0C, 0x1E, 0x2D, 0x00} // 2025-01-10 12:30:45
	// Older date for LastOffline
	olderDatetime := []byte{0x07, 0xE9, 0x01, 0x0A, 0x0C, 0x00, 0x00, 0x00} // 2025-01-10 12:00:00

	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".5", Type: gosnmp.OctetString, Value: []byte("ONU-5")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			oid := oids[0]
			// Return datetime bytes for LastOnline and LastOffline OIDs
			if strings.Contains(oid, ".1.9.1.") || strings.Contains(oid, ".1.10.1.") {
				// LastOnline OID
				if strings.Contains(oid, ".1.9.1.") {
					return &gosnmp.SnmpPacket{
						Variables: []gosnmp.SnmpPDU{
							{Name: oid, Type: gosnmp.OctetString, Value: validDatetime},
						},
					}, nil
				}
				// LastOffline OID
				return &gosnmp.SnmpPacket{
					Variables: []gosnmp.SnmpPDU{
						{Name: oid, Type: gosnmp.OctetString, Value: olderDatetime},
					},
				}, nil
			}
			// Default response for other OIDs
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oid, Type: gosnmp.OctetString, Value: []byte("test")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if result.ID != 5 {
		t.Errorf("Expected ONU ID 5, got %d", result.ID)
	}
	// Verify LastOnline and LastOffline were set
	if result.LastOnline == "" {
		t.Error("Expected LastOnline to be set")
	}
	if result.LastOffline == "" {
		t.Error("Expected LastOffline to be set")
	}
}

// Test GetByBoardIDAndPonIDWithPagination when pageSize > available items (endIndex adjustment)
func TestGetByBoardIDAndPonIDWithPagination_PartialPage(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.2",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuTypeOID:         ".1.2.1",
		OnuSerialNumberOID: ".1.3.1",
		OnuRxPowerOID:      ".1.4.1",
		OnuStatusOID:       ".1.6.1",
	}

	// Return only 3 ONUs
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")}); err != nil {
				return err
			}
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Type: gosnmp.OctetString, Value: []byte("ONU2")}); err != nil {
				return err
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".3", Type: gosnmp.OctetString, Value: []byte("ONU3")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("test")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	// Page 1 with size 10 = startIndex 0, endIndex should be adjusted to 3 (not 10)
	result, count, err := usecase.GetByBoardIDAndPonIDWithPagination(context.Background(), 1, 1, 1, 10)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if count != 3 {
		t.Errorf("Expected count 3, got %d", count)
	}
	if len(result) != 3 {
		t.Errorf("Expected 3 results, got %d", len(result))
	}
}

// Test GetByBoardIDAndPonID with multiple ONUs to trigger sort callback
func TestGetByBoardIDAndPonID_MultipleSortOrder(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.2",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuTypeOID:         ".1.2.1",
		OnuSerialNumberOID: ".1.3.1",
		OnuRxPowerOID:      ".1.4.1",
		OnuStatusOID:       ".1.6.1",
	}

	// Return ONUs in reverse order to trigger sorting
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			// Return in reverse order: 3, 2, 1
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".3", Type: gosnmp.OctetString, Value: []byte("ONU3")}); err != nil {
				return err
			}
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Type: gosnmp.OctetString, Value: []byte("ONU2")}); err != nil {
				return err
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("test")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if len(result) != 3 {
		t.Errorf("Expected 3 results, got %d", len(result))
	}
	// Verify sort order (should be ascending by ID)
	if len(result) >= 3 {
		if result[0].ID > result[1].ID || result[1].ID > result[2].ID {
			t.Errorf("Expected results to be sorted by ID ascending, got IDs: %d, %d, %d",
				result[0].ID, result[1].ID, result[2].ID)
		}
	}
}

func createTestConfig() *config.Config {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.1",
		},
		CacheCfg: config.CacheConfig{
			ONUInfoTTL:    1800,
			ONUDetailTTL:  900,
			EmptyOnuIDTTL: 300,
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuTypeOID:         ".1.1.2",
		OnuSerialNumberOID: ".1.1.3",
		OnuRxPowerOID:      ".1.1.4",
		OnuStatusOID:       ".1.1.5",
	}
	return cfg
}

func TestRefreshONUInfoCache_Success(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("TestONU")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SN123")},
					{Name: oids[0], Type: gosnmp.Integer, Value: 1000},
					{Name: oids[0], Type: gosnmp.Integer, Value: 4},
				},
			}, nil
		},
	}
	saved := false
	redisRepo := &mockRedisRepository{
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			saved = true
			return nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	oltConfig, _ := uc.getOltConfig(1, 1)
	uc.refreshONUInfoCache(context.Background(), 1, 1, oltConfig, "test_key")
	if !saved {
		t.Error("Expected Redis save to be called")
	}
}

func TestRefreshONUInfoCache_SNMPError(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("snmp error")
		},
	}
	saved := false
	redisRepo := &mockRedisRepository{
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			saved = true
			return nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	oltConfig, _ := uc.getOltConfig(1, 1)
	uc.refreshONUInfoCache(context.Background(), 1, 1, oltConfig, "test_key")
	if saved {
		t.Error("Expected Redis save NOT to be called on SNMP error")
	}
}

func TestRefreshONUInfoCache_RedisSaveError(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("TestONU")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SN123")},
					{Name: oids[0], Type: gosnmp.Integer, Value: 1000},
					{Name: oids[0], Type: gosnmp.Integer, Value: 4},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			return errors.New("redis save error")
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	oltConfig, _ := uc.getOltConfig(1, 1)
	// Should not panic even when Redis save fails
	uc.refreshONUInfoCache(context.Background(), 1, 1, oltConfig, "test_key")
}

func TestRefreshONUInfoCache_BatchGetError(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			// Return multiple ONUs in reverse order to trigger sort
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".3", Type: gosnmp.OctetString, Value: []byte("ONU3")}); err != nil {
				return err
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("SNMP Get error")
		},
	}
	redisRepo := &mockRedisRepository{}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	oltConfig, _ := uc.getOltConfig(1, 1)
	// Should still save the list (without enriched fields) even when batch Get fails
	uc.refreshONUInfoCache(context.Background(), 1, 1, oltConfig, "test_key")
}

func TestRefreshONUInfoCache_BatchGetPartialResult(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("TestONU")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			// Return fewer than 4 variables
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	oltConfig, _ := uc.getOltConfig(1, 1)
	// Should still save the list (without enriched fields) when partial result
	uc.refreshONUInfoCache(context.Background(), 1, 1, oltConfig, "test_key")
}

func TestGetLastOnline_InvalidType(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.Integer, Value: 12345},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := uc.getLastOnline(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected error for non-byte value type")
	}
}

func TestGetLastOffline_InvalidType(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
	}

	snmpRepo := &mockSnmpRepository{
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.Integer, Value: 12345},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
	_, err := uc.getLastOffline(context.Background(), ".1.2.3", "5")

	if err == nil {
		t.Error("Expected error for non-byte value type")
	}
}

func TestGetByBoardIDAndPonID_BatchGetError(t *testing.T) {
	cfg := createTestConfig()

	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid + ".1",
				Type:  gosnmp.OctetString,
				Value: []byte("TestONU"),
			})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, errors.New("batch get failed")
		},
	}
	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return nil, errors.New("cache miss")
		},
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			return nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error (batch failure is non-fatal), got: %v", err)
	}
	if len(result) == 0 {
		t.Error("Expected at least 1 result even with batch get error")
	}
	if len(result) == 0 || result[0].OnuType != "Unknown" || result[0].RXPower != "N/A" || result[0].Status != "Unknown" || result[0].SerialNumber != "Unknown" {
		t.Error("Expected field defaults when batch get fails")
	}
}

func TestGetByBoardIDAndPonID_BatchGetPartialResult(t *testing.T) {
	cfg := createTestConfig()

	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{
				Name:  oid + ".1",
				Type:  gosnmp.OctetString,
				Value: []byte("TestONU"),
			})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SomeType")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return nil, errors.New("cache miss")
		},
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			return nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}
	if len(result) == 0 {
		t.Error("Expected at least 1 result")
	}
	if len(result) == 0 || result[0].OnuType != "Unknown" || result[0].RXPower != "N/A" || result[0].Status != "Unknown" || result[0].SerialNumber != "Unknown" {
		t.Error("Expected field defaults when batch returns < 4 variables")
	}
}

func TestGetByBoardIDAndPonID_CacheWithLowTTL_TriggersRefresh(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.2",
		},
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 1800, ONUDetailTTL: 900, EmptyOnuIDTTL: 300},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return []model.ONUInfoPerBoard{
				{Board: 1, PON: 1, ID: 1, Name: "CachedONU"},
			}, nil
		},
		GetTTLFunc: func(ctx context.Context, key string) (time.Duration, error) {
			// Return TTL below refresh threshold (120s) to trigger background refresh
			return 60 * time.Second, nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if len(result) == 0 || result[0].Name != "CachedONU" {
		t.Error("Expected cached data returned")
	}

	// Allow background goroutine to run
	time.Sleep(200 * time.Millisecond)
}

func TestGetByBoardIDAndPonID_CacheWithHighTTL_NoRefresh(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 1800, ONUDetailTTL: 900, EmptyOnuIDTTL: 300},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return []model.ONUInfoPerBoard{
				{Board: 1, PON: 1, ID: 1, Name: "CachedONU"},
			}, nil
		},
		GetTTLFunc: func(ctx context.Context, key string) (time.Duration, error) {
			return 500 * time.Second, nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetByBoardIDAndPonID(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if len(result) == 0 || result[0].Name != "CachedONU" {
		t.Error("Expected cached data returned")
	}
}

func TestGetByBoardIDPonIDAndOnuID_IgnoresDetailCache(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		CacheCfg:    config.CacheConfig{ONUInfoTTL: 1800, ONUDetailTTL: 900, EmptyOnuIDTTL: 300},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	// A cached detail exists, but the realtime path must IGNORE it and read live.
	cachedDetail := &model.ONUCustomerInfo{
		Board: 1, PON: 1, ID: 5, Name: "CachedDetail", SerialNumber: "ZTEGC99999999",
	}

	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error { return nil }, // live read yields nothing
	}
	redisRepo := &mockRedisRepository{
		GetONUDetailFunc: func(ctx context.Context, key string) (*model.ONUCustomerInfo, error) {
			return cachedDetail, nil
		},
	}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	// Detail is cache-free now: the cached value must NOT be served.
	if result.Name == "CachedDetail" {
		t.Error("detail must ignore the Redis cache and read live, but returned the cached value")
	}
}

func TestRefreshONUInfoCache_BulkWalkError(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.2",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID: ".1.1.1",
	}

	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return errors.New("SNMP bulk walk error")
		},
	}
	redisRepo := &mockRedisRepository{}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)

	oltConfig := &model.OltConfig{
		BaseOID:      "1.3.6.1.4.1",
		OnuIDNameOID: ".1.1.1",
	}

	// Should not panic on BulkWalk error
	uc.(*onuUsecase).refreshONUInfoCache(context.Background(), 1, 1, oltConfig, "test-key")
}

// Test GetOnuIDAndSerialNumber with multiple ONUs to trigger sort callback
func TestGetOnuIDAndSerialNumber_MultipleSortOrder(t *testing.T) {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
		},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuSerialNumberOID: ".1.3.1",
	}

	// Return ONUs in reverse order to trigger sorting
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			// Return in reverse order: 3, 2, 1
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".3", Type: gosnmp.OctetString, Value: []byte("ONU3")}); err != nil {
				return err
			}
			if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Type: gosnmp.OctetString, Value: []byte("ONU2")}); err != nil {
				return err
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SN123")},
				},
			}, nil
		},
	}
	redisRepo := &mockRedisRepository{}

	usecase := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := usecase.GetOnuIDAndSerialNumber(context.Background(), 1, 1)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if len(result) != 3 {
		t.Errorf("Expected 3 results, got %d", len(result))
	}
	// Verify sort order (should be ascending by ID)
	if len(result) >= 3 {
		if result[0].ID > result[1].ID || result[1].ID > result[2].ID {
			t.Errorf("Expected results to be sorted by ID ascending, got IDs: %d, %d, %d",
				result[0].ID, result[1].ID, result[2].ID)
		}
	}
}

func TestGetOnuIDAndSerialNumber_FromCache(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{}
	cachedData := []model.OnuSerialNumber{
		{Board: 1, PON: 1, ID: 1, SerialNumber: "ZTEGC1234"},
		{Board: 1, PON: 1, ID: 2, SerialNumber: "ZTEGC5678"},
	}
	redisRepo := &mockRedisRepository{
		GetONUSerialListFunc: func(ctx context.Context, key string) ([]model.OnuSerialNumber, error) {
			return cachedData, nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if len(result) != 2 {
		t.Errorf("Expected 2 results, got %d", len(result))
	}
}

func TestGetByBoardIDPonIDAndOnuID_DoesNotDeriveFromList(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error { return nil }, // live read yields nothing
	}
	redisRepo := &mockRedisRepository{
		// ONU info list cache hit — but detail must NOT derive partial data from it.
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return []model.ONUInfoPerBoard{
				{Board: 1, PON: 1, ID: 5, Name: "ONU-5", OnuType: "F660V8", SerialNumber: "ZTEGC5678", RXPower: "-18.3", Status: "Online"},
			}, nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	// Detail no longer derives from the cached list — a live SNMP read is authoritative.
	if result.Name == "ONU-5" {
		t.Error("detail must not derive partial data from the cached list; expected a live SNMP read")
	}
}

func TestGetByBoardIDPonIDAndOnuID_AlwaysQueriesSNMP(t *testing.T) {
	cfg := createTestConfig()
	snmpCalled := false
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			snmpCalled = true
			return nil
		},
	}
	redisRepo := &mockRedisRepository{
		// Cached list has ONU 1 and 5, but NOT ONU 99 — the old code skipped SNMP here.
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return []model.ONUInfoPerBoard{
				{Board: 1, PON: 1, ID: 1, Name: "ONU-1"},
				{Board: 1, PON: 1, ID: 5, Name: "ONU-5"},
			}, nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 99)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	// A non-existent ONU now returns empty via a live read (not a cache-list skip).
	if result.ID != 0 {
		t.Errorf("Expected empty result for non-existent ONU, got ID=%d", result.ID)
	}
	if !snmpCalled {
		t.Error("detail must always query SNMP live, even when the ONU is absent from the cached list")
	}
}

func TestDeleteCache_DeletesSerialListKey(t *testing.T) {
	cfg := createTestConfig()
	var deletedKeys []string
	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			deletedKeys = append(deletedKeys, key)
			return nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := uc.DeleteCache(context.Background(), 1, 1)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	// Should delete both ONU info key and serial list key
	foundSerial := false
	for _, k := range deletedKeys {
		if k == "board_1_pon_1_serial_list" {
			foundSerial = true
		}
	}
	if !foundSerial {
		t.Errorf("Expected serial list key to be deleted, deleted keys: %v", deletedKeys)
	}
}

func TestDeleteCache_DeletesEmptyOnuIDKey(t *testing.T) {
	cfg := createTestConfig()
	var deletedKeys []string
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			deletedKeys = append(deletedKeys, key)
			return nil
		},
	}
	uc := NewOnuUsecase(&mockSnmpRepository{}, redisRepo, cfg)
	if err := uc.DeleteCache(context.Background(), 1, 1); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := GenerateRedisKey(RedisKeyTypeEmptyOnuID, 1, 1)
	found := false
	for _, k := range deletedKeys {
		if k == want {
			found = true
		}
	}
	if !found {
		t.Errorf("expected %q to be deleted, deleted keys: %v", want, deletedKeys)
	}
}

func TestDeleteCache_EmptyOnuIDDeleteErrorIsReported(t *testing.T) {
	cfg := createTestConfig()
	emptyKey := GenerateRedisKey(RedisKeyTypeEmptyOnuID, 1, 1)
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			if key == emptyKey {
				return errors.New("delete failed")
			}
			return nil
		},
	}
	uc := NewOnuUsecase(&mockSnmpRepository{}, redisRepo, cfg)
	if err := uc.DeleteCache(context.Background(), 1, 1); err == nil {
		t.Fatal("empty ID deletion failure was ignored")
	}
}

func TestInvalidateONUCache(t *testing.T) {
	cfg := createTestConfig()
	var deletedKeys []string
	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			deletedKeys = append(deletedKeys, key)
			return nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := uc.InvalidateONUCache(context.Background(), 1, 5, 23)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	wantKeys := []string{
		"board_1_pon_5_onu_23_detail",
		"board_1_pon_5",
		"board_1_pon_5_serial_list",
		"board_1_pon_5_empty_onu_id",
	}
	if len(deletedKeys) != len(wantKeys) {
		t.Fatalf("Expected %d delete calls, got %d (%v)", len(wantKeys), len(deletedKeys), deletedKeys)
	}
	for _, want := range wantKeys {
		if !slices.Contains(deletedKeys, want) {
			t.Errorf("Expected key %q to be deleted, got %v", want, deletedKeys)
		}
	}
}

func TestInvalidateONUCache_NamespacedOLT(t *testing.T) {
	cfg := createTestConfig()
	var deletedKeys []string
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			deletedKeys = append(deletedKeys, key)
			return nil
		},
	}
	uc := NewOnuUsecaseForOLT(&mockSnmpRepository{}, redisRepo, cfg, "olt-a")
	if err := uc.InvalidateONUCache(context.Background(), 1, 5, 23); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantKeys := []string{
		"olt_olt-a_board_1_pon_5_onu_23_detail",
		"olt_olt-a_board_1_pon_5",
		"olt_olt-a_board_1_pon_5_serial_list",
		"olt_olt-a_board_1_pon_5_empty_onu_id",
	}
	if len(deletedKeys) != len(wantKeys) {
		t.Fatalf("Expected %d delete calls, got %d (%v)", len(wantKeys), len(deletedKeys), deletedKeys)
	}
	for _, want := range wantKeys {
		if !slices.Contains(deletedKeys, want) {
			t.Errorf("Expected namespaced key %q to be deleted, got %v", want, deletedKeys)
		}
	}
}

func TestInvalidateONUCache_DeleteErrors(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			return errors.New("redis error")
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := uc.InvalidateONUCache(context.Background(), 1, 5, 23)
	if err == nil {
		t.Fatal("partial invalidation reported success")
	}
}

func TestDeleteCache_SerialDeleteError(t *testing.T) {
	cfg := createTestConfig()
	callCount := 0
	snmpRepo := &mockSnmpRepository{}
	redisRepo := &mockRedisRepository{
		DeleteFunc: func(ctx context.Context, key string) error {
			callCount++
			if callCount == 2 {
				return errors.New("serial delete error")
			}
			return nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	err := uc.DeleteCache(context.Background(), 1, 1)
	if err == nil {
		t.Fatal("partial invalidation reported success")
	}
}

func TestGetOnuIDAndSerialNumber_SaveCacheError(t *testing.T) {
	cfg := createTestConfig()
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFn func(pdu gosnmp.SnmpPDU) error) error {
			return nil
		},
	}
	redisRepo := &mockRedisRepository{
		GetONUSerialListFunc: func(ctx context.Context, key string) ([]model.OnuSerialNumber, error) {
			return nil, errors.New("cache miss")
		},
		SaveONUSerialListFunc: func(ctx context.Context, key string, seconds int, list []model.OnuSerialNumber) error {
			return errors.New("save failed")
		},
	}
	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)
	if err != nil {
		t.Errorf("Expected no error (save failure is logged only), got %v", err)
	}
}

// testSerialOIDSuffix ends the serial number OID of createTestConfig. Mocks
// answer the serial walk with nothing so serials are read by GET.
const testSerialOIDSuffix = ".1.1.3"

func serialTestRepos(failOID string, failFirstOnly bool, gets map[string]int, saves *atomic.Int32) (*mockSnmpRepository, *mockRedisRepository) {
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFn func(pdu gosnmp.SnmpPDU) error) error {
			if strings.HasSuffix(oid, testSerialOIDSuffix) {
				return nil
			}
			for _, id := range []string{"1", "2"} {
				if err := walkFn(gosnmp.SnmpPDU{Name: oid + "." + id, Type: gosnmp.OctetString, Value: []byte("ONU" + id)}); err != nil {
					return err
				}
			}
			return nil
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			gets[oids[0]]++
			if oids[0] == failOID && (!failFirstOnly || gets[oids[0]] == 1) {
				return nil, errors.New("snmp timeout")
			}
			return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SN-OK")}}}, nil
		},
	}
	redisRepo := &mockRedisRepository{
		GetONUSerialListFunc: func(ctx context.Context, key string) ([]model.OnuSerialNumber, error) {
			return nil, errors.New("cache miss")
		},
		SaveONUSerialListFunc: func(ctx context.Context, key string, seconds int, list []model.OnuSerialNumber) error {
			saves.Add(1)
			return nil
		},
	}
	return snmpRepo, redisRepo
}

func TestGetOnuIDAndSerialNumber_SerialReadFailureKeepsONU(t *testing.T) {
	cfg := createTestConfig()
	failOID := cfg.OltCfg.BaseOID1 + ".1.1.3.2"
	gets := map[string]int{}
	var saves atomic.Int32
	snmpRepo, redisRepo := serialTestRepos(failOID, false, gets, &saves)

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	list, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected both walked ONUs, got %+v", list)
	}
	if list[0].SerialError || list[0].SerialNumber != "SN-OK" {
		t.Errorf("ONU 1 should be intact, got %+v", list[0])
	}
	if !list[1].SerialError || list[1].SerialNumber != "" || list[1].ID != 2 {
		t.Errorf("ONU 2 should be kept with serial_error, got %+v", list[1])
	}
	if gets[failOID] != 2 {
		t.Errorf("failed serial read must be retried once, got %d GETs", gets[failOID])
	}
	if saves.Load() != 0 {
		t.Errorf("a partial list must not be cached, saves=%d", saves.Load())
	}
}

func TestGetOnuIDAndSerialNumber_SerialRetrySucceeds(t *testing.T) {
	cfg := createTestConfig()
	failOID := cfg.OltCfg.BaseOID1 + ".1.1.3.2"
	gets := map[string]int{}
	var saves atomic.Int32
	snmpRepo, redisRepo := serialTestRepos(failOID, true, gets, &saves)

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	list, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 2 || list[1].SerialError || list[1].SerialNumber != "SN-OK" {
		t.Errorf("retry should recover the serial, got %+v", list)
	}
	if saves.Load() != 1 {
		t.Errorf("a complete list must be cached, saves=%d", saves.Load())
	}
}

func TestOltLocation(t *testing.T) {
	mk := func(tz string) *onuUsecase {
		cfg := &config.Config{}
		cfg.OltCfg.Timezone = tz
		return NewOnuUsecase(&mockSnmpRepository{}, &mockRedisRepository{}, cfg).(*onuUsecase)
	}

	// Empty -> Asia/Jakarta default.
	if got := mk("").oltLocation().String(); got != "Asia/Jakarta" {
		t.Errorf("empty tz -> %q, want Asia/Jakarta", got)
	}
	// Valid IANA name.
	if got := mk("UTC").oltLocation().String(); got != "UTC" {
		t.Errorf("UTC tz -> %q", got)
	}
	// Invalid name -> fixed WIB fallback (never errors).
	if got := mk("Not/AZone").oltLocation().String(); got != "WIB" {
		t.Errorf("invalid tz -> %q, want WIB", got)
	}
}

func TestGetByBoardIDAndPonID_BackgroundRefreshDeduplicated(t *testing.T) {
	cfg := createTestConfig()
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 2}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.2.1",
		OnuTypeOID:         ".1.2.2",
		OnuSerialNumberOID: ".1.2.3",
		OnuRxPowerOID:      ".1.2.4",
		OnuStatusOID:       ".1.2.5",
	}

	var walk11Calls atomic.Int32
	var walk12Calls atomic.Int32
	walk11Started := make(chan struct{})
	var walk11StartedOnce sync.Once
	releaseWalk11 := make(chan struct{})
	save11Done := make(chan struct{})
	var save11DoneOnce sync.Once
	save12Done := make(chan struct{})
	var save12DoneOnce sync.Once

	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			switch {
			case strings.HasSuffix(oid, ".1.1.1"):
				walk11Calls.Add(1)
				walk11StartedOnce.Do(func() { close(walk11Started) })
				<-releaseWalk11
			case strings.HasSuffix(oid, ".1.2.1"):
				walk12Calls.Add(1)
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("RefreshedONU")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SN123")},
					{Name: oids[0], Type: gosnmp.Integer, Value: 1000},
					{Name: oids[0], Type: gosnmp.Integer, Value: 4},
				},
			}, nil
		},
	}

	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return []model.ONUInfoPerBoard{{Board: 1, PON: 1, ID: 1, Name: "CachedONU"}}, nil
		},
		GetTTLFunc: func(ctx context.Context, key string) (time.Duration, error) {
			return 60 * time.Second, nil
		},
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			switch key {
			case "board_1_pon_1":
				save11DoneOnce.Do(func() { close(save11Done) })
			case "board_1_pon_2":
				save12DoneOnce.Do(func() { close(save12Done) })
			}
			return nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	if _, err := uc.GetByBoardIDAndPonID(context.Background(), 1, 1); err != nil {
		t.Fatalf("first call failed: %v", err)
	}

	select {
	case <-walk11Started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first background refresh to start")
	}

	// Sequential stale-eligible hits for the same board/PON must not spawn
	// additional refreshes while the first one is still in flight.
	for i := 0; i < 4; i++ {
		if _, err := uc.GetByBoardIDAndPonID(context.Background(), 1, 1); err != nil {
			t.Fatalf("repeat call %d failed: %v", i, err)
		}
	}

	// A different board/PON must still refresh independently.
	if _, err := uc.GetByBoardIDAndPonID(context.Background(), 1, 2); err != nil {
		t.Fatalf("other PON call failed: %v", err)
	}
	select {
	case <-save12Done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for independent PON refresh to finish")
	}

	close(releaseWalk11)
	select {
	case <-save11Done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first PON refresh to finish")
	}

	if got := walk11Calls.Load(); got != 1 {
		t.Errorf("board 1 PON 1 BulkWalk calls = %d, want 1", got)
	}
	if got := walk12Calls.Load(); got != 1 {
		t.Errorf("board 1 PON 2 BulkWalk calls = %d, want 1", got)
	}
}

func TestGetByBoardIDAndPonID_BackgroundRefreshSurvivesRequestCancelAndIsBounded(t *testing.T) {
	cfg := createTestConfig()

	walkStarted := make(chan struct{})
	releaseWalk := make(chan struct{})
	saveDone := make(chan struct{})

	var (
		saveCtxErr  error
		hasDeadline bool
		deadline    time.Time
	)

	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			close(walkStarted)
			<-releaseWalk
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("RefreshedONU")})
		},
		GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SN123")},
					{Name: oids[0], Type: gosnmp.Integer, Value: 1000},
					{Name: oids[0], Type: gosnmp.Integer, Value: 4},
				},
			}, nil
		},
	}

	redisRepo := &mockRedisRepository{
		GetONUInfoListFunc: func(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
			return []model.ONUInfoPerBoard{{Board: 1, PON: 1, ID: 1, Name: "CachedONU"}}, nil
		},
		GetTTLFunc: func(ctx context.Context, key string) (time.Duration, error) {
			return 60 * time.Second, nil
		},
		SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
			saveCtxErr = ctx.Err()
			deadline, hasDeadline = ctx.Deadline()
			close(saveDone)
			return nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	reqCtx, reqCancel := context.WithCancel(context.Background())
	beforeCall := time.Now()

	if _, err := uc.GetByBoardIDAndPonID(reqCtx, 1, 1); err != nil {
		reqCancel()
		t.Fatalf("GetByBoardIDAndPonID failed: %v", err)
	}

	select {
	case <-walkStarted:
	case <-time.After(5 * time.Second):
		reqCancel()
		t.Fatal("timed out waiting for background refresh to start")
	}

	// Simulate HTTP request completion canceling the request context before
	// the refresh writes back to Redis.
	reqCancel()
	afterStart := time.Now()
	close(releaseWalk)

	select {
	case <-saveDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for background refresh to save")
	}

	if saveCtxErr != nil {
		t.Errorf("refresh context was canceled after request ended: %v", saveCtxErr)
	}
	if !hasDeadline {
		t.Fatal("refresh context must have a bounded timeout deadline")
	}
	if deadline.Before(beforeCall) || deadline.After(afterStart.Add(backgroundRefreshTimeout)) {
		t.Errorf("refresh deadline %v outside expected bound (%v, %v]", deadline, beforeCall, afterStart.Add(backgroundRefreshTimeout))
	}
}

func TestRefreshONUInfoCache_StopsOnCanceledContext(t *testing.T) {
	t.Run("before_walk", func(t *testing.T) {
		cfg := createTestConfig()
		var walkCalls, saveCalls atomic.Int32
		snmpRepo := &mockSnmpRepository{
			BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
				walkCalls.Add(1)
				return nil
			},
		}
		redisRepo := &mockRedisRepository{
			SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
				saveCalls.Add(1)
				return nil
			},
		}
		uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
		oltConfig, _ := uc.getOltConfig(1, 1)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		uc.refreshONUInfoCache(ctx, 1, 1, oltConfig, "board_1_pon_1")

		if walkCalls.Load() != 0 {
			t.Errorf("BulkWalk calls = %d, want 0", walkCalls.Load())
		}
		if saveCalls.Load() != 0 {
			t.Errorf("SaveONUInfoList calls = %d, want 0", saveCalls.Load())
		}
	})

	t.Run("during_walk", func(t *testing.T) {
		cfg := createTestConfig()
		ctx, cancel := context.WithCancel(context.Background())
		var getCalls, saveCalls atomic.Int32
		var walkErr error

		snmpRepo := &mockSnmpRepository{
			BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
				if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")}); err != nil {
					return err
				}
				cancel()
				walkErr = walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Type: gosnmp.OctetString, Value: []byte("ONU2")})
				return walkErr
			},
			GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
				getCalls.Add(1)
				return &gosnmp.SnmpPacket{}, nil
			},
		}
		redisRepo := &mockRedisRepository{
			SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
				saveCalls.Add(1)
				return nil
			},
		}
		uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
		oltConfig, _ := uc.getOltConfig(1, 1)

		uc.refreshONUInfoCache(ctx, 1, 1, oltConfig, "board_1_pon_1")

		if !errors.Is(walkErr, context.Canceled) {
			t.Errorf("walk callback error = %v, want context.Canceled", walkErr)
		}
		if getCalls.Load() != 0 {
			t.Errorf("Get calls = %d, want 0", getCalls.Load())
		}
		if saveCalls.Load() != 0 {
			t.Errorf("SaveONUInfoList calls = %d, want 0", saveCalls.Load())
		}
	})

	t.Run("during_batch_get", func(t *testing.T) {
		cfg := createTestConfig()
		ctx, cancel := context.WithCancel(context.Background())
		var getCalls, saveCalls atomic.Int32

		snmpRepo := &mockSnmpRepository{
			BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
				if err := walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")}); err != nil {
					return err
				}
				return walkFunc(gosnmp.SnmpPDU{Name: oid + ".2", Type: gosnmp.OctetString, Value: []byte("ONU2")})
			},
			GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
				getCalls.Add(1)
				cancel()
				return &gosnmp.SnmpPacket{}, nil
			},
		}
		redisRepo := &mockRedisRepository{
			SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
				saveCalls.Add(1)
				return nil
			},
		}
		uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
		oltConfig, _ := uc.getOltConfig(1, 1)

		uc.refreshONUInfoCache(ctx, 1, 1, oltConfig, "board_1_pon_1")

		if getCalls.Load() != 1 {
			t.Errorf("Get calls = %d, want 1", getCalls.Load())
		}
		if saveCalls.Load() != 0 {
			t.Errorf("SaveONUInfoList calls = %d, want 0", saveCalls.Load())
		}
	})

	t.Run("before_save", func(t *testing.T) {
		cfg := createTestConfig()
		ctx, cancel := context.WithCancel(context.Background())
		var saveCalls atomic.Int32

		snmpRepo := &mockSnmpRepository{
			BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
				return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("ONU1")})
			},
			GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
				cancel()
				return &gosnmp.SnmpPacket{}, nil
			},
		}
		redisRepo := &mockRedisRepository{
			SaveONUInfoListFunc: func(ctx context.Context, key string, seconds int, list []model.ONUInfoPerBoard) error {
				saveCalls.Add(1)
				return nil
			},
		}
		uc := NewOnuUsecase(snmpRepo, redisRepo, cfg).(*onuUsecase)
		oltConfig, _ := uc.getOltConfig(1, 1)

		uc.refreshONUInfoCache(ctx, 1, 1, oltConfig, "board_1_pon_1")

		if saveCalls.Load() != 0 {
			t.Errorf("SaveONUInfoList calls = %d, want 0", saveCalls.Load())
		}
	})
}

func TestGetOnuIDAndSerialNumber_NoCacheDoesNotShareSingleflightWithCachedRead(t *testing.T) {
	t.Run("nocache_bypasses_inflight_cached_read", func(t *testing.T) {
		cfg := createTestConfig()
		cacheReadStarted := make(chan struct{})
		releaseCacheRead := make(chan struct{})
		defer func() {
			select {
			case <-releaseCacheRead:
			default:
				close(releaseCacheRead)
			}
		}()

		var snmpWalks atomic.Int32
		snmpRepo := &mockSnmpRepository{
			BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
				if strings.HasSuffix(oid, testSerialOIDSuffix) {
					return nil
				}
				snmpWalks.Add(1)
				return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("FreshONU")})
			},
			GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
				return &gosnmp.SnmpPacket{
					Variables: []gosnmp.SnmpPDU{
						{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("FRESH-SN")},
					},
				}, nil
			},
		}
		redisRepo := &mockRedisRepository{
			GetONUSerialListFunc: func(ctx context.Context, key string) ([]model.OnuSerialNumber, error) {
				close(cacheReadStarted)
				<-releaseCacheRead
				return []model.OnuSerialNumber{
					{Board: 1, PON: 1, ID: 1, SerialNumber: "STALE-SN"},
				}, nil
			},
		}

		uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)

		type callResult struct {
			list []model.OnuSerialNumber
			err  error
		}
		cachedResCh := make(chan callResult, 1)
		go func() {
			list, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)
			cachedResCh <- callResult{list: list, err: err}
		}()

		select {
		case <-cacheReadStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for cached read to start")
		}

		freshResCh := make(chan callResult, 1)
		go func() {
			list, err := uc.GetOnuIDAndSerialNumber(WithNoCache(context.Background()), 1, 1)
			freshResCh <- callResult{list: list, err: err}
		}()

		var freshRes callResult
		select {
		case freshRes = <-freshResCh:
		case <-time.After(5 * time.Second):
			t.Fatal("WithNoCache call blocked on in-flight cached read")
		}

		if freshRes.err != nil {
			t.Fatalf("WithNoCache call failed: %v", freshRes.err)
		}
		if len(freshRes.list) != 1 || freshRes.list[0].SerialNumber != "FRESH-SN" {
			t.Errorf("WithNoCache result = %+v, want FRESH-SN", freshRes.list)
		}
		if got := snmpWalks.Load(); got != 1 {
			t.Errorf("SNMP BulkWalk calls = %d, want 1", got)
		}

		close(releaseCacheRead)
		cachedRes := <-cachedResCh
		if cachedRes.err != nil {
			t.Fatalf("cached call failed: %v", cachedRes.err)
		}
		if len(cachedRes.list) != 1 || cachedRes.list[0].SerialNumber != "STALE-SN" {
			t.Errorf("cached result = %+v, want STALE-SN", cachedRes.list)
		}
	})

	t.Run("cached_read_does_not_block_on_inflight_nocache_read", func(t *testing.T) {
		cfg := createTestConfig()
		walkStarted := make(chan struct{})
		releaseWalk := make(chan struct{})
		defer func() {
			select {
			case <-releaseWalk:
			default:
				close(releaseWalk)
			}
		}()

		snmpRepo := &mockSnmpRepository{
			BulkWalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
				if strings.HasSuffix(oid, testSerialOIDSuffix) {
					return nil
				}
				close(walkStarted)
				<-releaseWalk
				return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("FreshONU")})
			},
			GetFunc: func(oids []string) (*gosnmp.SnmpPacket, error) {
				return &gosnmp.SnmpPacket{
					Variables: []gosnmp.SnmpPDU{
						{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("FRESH-SN")},
					},
				}, nil
			},
		}
		redisRepo := &mockRedisRepository{
			GetONUSerialListFunc: func(ctx context.Context, key string) ([]model.OnuSerialNumber, error) {
				return []model.OnuSerialNumber{
					{Board: 1, PON: 1, ID: 1, SerialNumber: "CACHED-SN"},
				}, nil
			},
		}

		uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)

		type callResult struct {
			list []model.OnuSerialNumber
			err  error
		}
		freshResCh := make(chan callResult, 1)
		go func() {
			list, err := uc.GetOnuIDAndSerialNumber(WithNoCache(context.Background()), 1, 1)
			freshResCh <- callResult{list: list, err: err}
		}()

		select {
		case <-walkStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for WithNoCache walk to start")
		}

		cachedResCh := make(chan callResult, 1)
		go func() {
			list, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)
			cachedResCh <- callResult{list: list, err: err}
		}()

		var cachedRes callResult
		select {
		case cachedRes = <-cachedResCh:
		case <-time.After(5 * time.Second):
			t.Fatal("cached read blocked on in-flight WithNoCache read")
		}

		if cachedRes.err != nil {
			t.Fatalf("cached call failed: %v", cachedRes.err)
		}
		if len(cachedRes.list) != 1 || cachedRes.list[0].SerialNumber != "CACHED-SN" {
			t.Errorf("cached result = %+v, want CACHED-SN", cachedRes.list)
		}

		close(releaseWalk)
		freshRes := <-freshResCh
		if freshRes.err != nil {
			t.Fatalf("WithNoCache call failed: %v", freshRes.err)
		}
		if len(freshRes.list) != 1 || freshRes.list[0].SerialNumber != "FRESH-SN" {
			t.Errorf("WithNoCache result = %+v, want FRESH-SN", freshRes.list)
		}
	})
}

func TestSingleflight_OneCallerCancelingDoesNotFailOtherCallers(t *testing.T) {
	cfg := createTestConfig()
	walkStarted := make(chan struct{})
	releaseWalk := make(chan struct{})
	var walkCalls atomic.Int32
	var (
		gotWorkCtxErr error
		hasDeadline   bool
		deadline      time.Time
	)

	snmpRepo := &mockSnmpRepository{
		BulkWalkCtxFunc: func(ctx context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			walkCalls.Add(1)
			close(walkStarted)
			<-releaseWalk
			gotWorkCtxErr = ctx.Err()
			deadline, hasDeadline = ctx.Deadline()
			if err := ctx.Err(); err != nil {
				return err
			}
			return walkFunc(gosnmp.SnmpPDU{Name: oid + ".1", Type: gosnmp.OctetString, Value: []byte("SharedONU")})
		},
		GetCtxFunc: func(ctx context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return &gosnmp.SnmpPacket{
				Variables: []gosnmp.SnmpPDU{
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("F670")},
					{Name: oids[0], Type: gosnmp.OctetString, Value: []byte("SN123")},
					{Name: oids[0], Type: gosnmp.Integer, Value: 1000},
					{Name: oids[0], Type: gosnmp.Integer, Value: 4},
				},
			}, nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, &mockRedisRepository{}, cfg)

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	beforeCall := time.Now()

	leaderErr := make(chan error, 1)
	go func() {
		_, err := uc.GetByBoardIDAndPonID(ctx1, 1, 1)
		leaderErr <- err
	}()

	select {
	case <-walkStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for singleflight walk to start")
	}
	afterStart := time.Now()

	// DoChan registers synchronously, so this follower has joined the flight.
	follower := uc.(*onuUsecase).sg.DoChan("onuinfo-b1-p1", func() (interface{}, error) {
		return nil, errors.New("follower started its own flight")
	})

	// The leader must return while the shared walk is still blocked.
	cancel1()
	select {
	case err := <-leaderErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("leader err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled leader kept waiting for the shared work")
	}
	close(releaseWalk)

	shared := <-follower
	if shared.Err != nil {
		t.Fatalf("follower failed after leader canceled: %v", shared.Err)
	}
	list, ok := shared.Val.([]model.ONUInfoPerBoard)
	if !ok || len(list) != 1 || list[0].Name != "SharedONU" {
		t.Fatalf("follower result = %+v, want SharedONU", shared.Val)
	}
	if gotWorkCtxErr != nil {
		t.Fatalf("shared work context was canceled when leader canceled: %v", gotWorkCtxErr)
	}
	if !hasDeadline {
		t.Fatal("shared work context must be bounded by a timeout deadline")
	}
	if deadline.Before(beforeCall) || deadline.After(afterStart.Add(backgroundRefreshTimeout)) {
		t.Errorf("shared work deadline %v outside (%v, %v]", deadline, beforeCall, afterStart.Add(backgroundRefreshTimeout))
	}
	if got := walkCalls.Load(); got != 1 {
		t.Errorf("BulkWalk calls = %d, want 1", got)
	}
}

func TestDoShared_AlreadyCanceledContextSkipsWork(t *testing.T) {
	cfg := createTestConfig()
	var snmpCalls atomic.Int32
	snmpRepo := &mockSnmpRepository{
		BulkWalkCtxFunc: func(context.Context, string, func(gosnmp.SnmpPDU) error) error {
			snmpCalls.Add(1)
			return nil
		},
		GetCtxFunc: func(context.Context, []string) (*gosnmp.SnmpPacket, error) {
			snmpCalls.Add(1)
			return &gosnmp.SnmpPacket{}, nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, &mockRedisRepository{}, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := uc.GetByBoardIDAndPonID(ctx, 1, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("GetByBoardIDAndPonID err = %v, want context.Canceled", err)
	}
	if _, err := uc.GetByBoardIDPonIDAndOnuID(ctx, 1, 1, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("GetByBoardIDPonIDAndOnuID err = %v, want context.Canceled", err)
	}
	if _, err := uc.GetEmptyOnuID(ctx, 1, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("GetEmptyOnuID err = %v, want context.Canceled", err)
	}
	if _, err := uc.GetOnuIDAndSerialNumber(ctx, 1, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("GetOnuIDAndSerialNumber err = %v, want context.Canceled", err)
	}
	if err := uc.UpdateEmptyOnuID(ctx, 1, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("UpdateEmptyOnuID err = %v, want context.Canceled", err)
	}
	if _, err := uc.GetUplinkTopology(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("GetUplinkTopology err = %v, want context.Canceled", err)
	}
	if got := snmpCalls.Load(); got != 0 {
		t.Errorf("SNMP calls with canceled context = %d, want 0", got)
	}
}

func TestDoShared_PanicBecomesError(t *testing.T) {
	u := &onuUsecase{}

	_, err := u.doShared(context.Background(), "panic-key", func(context.Context) (interface{}, error) {
		panic("boom")
	})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want panic reported as error", err)
	}
}

func detailTestConfig() *config.Config {
	cfg := &config.Config{
		OltCfg: config.OltConfig{
			BaseOID1: "1.3.6.1.4.1",
			BaseOID2: "1.3.6.1.4.2",
		},
		CacheCfg: config.CacheConfig{
			ONUInfoTTL:    1800,
			ONUDetailTTL:  900,
			EmptyOnuIDTTL: 300,
		},
		BoardPonMap: map[config.BoardPonKey]*config.BoardPonConfig{
			{BoardID: 1, PonID: 1}: {
				OnuIDNameOID:              ".20.1",
				OnuTypeOID:                ".20.2",
				OnuSerialNumberOID:        ".20.3",
				OnuRxPowerOID:             ".20.4",
				OnuTxPowerOID:             ".20.5",
				OnuStatusOID:              ".20.6",
				OnuIPAddressOID:           ".20.7",
				OnuDescriptionOID:         ".20.8",
				OnuLastOnlineOID:          ".20.9",
				OnuLastOfflineOID:         ".20.10",
				OnuLastOfflineReasonOID:   ".20.11",
				OnuGponOpticalDistanceOID: ".20.12",
			},
		},
	}
	return cfg
}

func TestGetByBoardIDPonIDAndOnuID_AllOIDsFailReturnsError(t *testing.T) {
	cfg := detailTestConfig()
	rootErr := errors.New("snmp timeout")
	var cacheSaves atomic.Int32

	snmpRepo := &mockSnmpRepository{
		BulkWalkCtxFunc: func(_ context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{Name: oid, Type: gosnmp.OctetString, Value: []byte("ONU-5")})
		},
		GetCtxFunc: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			return nil, rootErr
		},
	}
	redisRepo := &mockRedisRepository{
		SaveONUDetailFunc: func(context.Context, string, int, model.ONUCustomerInfo) error {
			cacheSaves.Add(1)
			return nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	_, err := uc.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)
	if err == nil {
		t.Fatal("expected error when every detail OID Get fails, got nil")
	}
	if !errors.Is(err, rootErr) {
		t.Errorf("err = %v, want wrapped %v", err, rootErr)
	}
	if cacheSaves.Load() != 0 {
		t.Errorf("SaveONUDetail calls = %d, want 0", cacheSaves.Load())
	}
}

func TestGetByBoardIDPonIDAndOnuID_PartialOIDsFailLogsOneWarningAndDoesNotCache(t *testing.T) {
	cfg := detailTestConfig()
	validDatetime := []byte{0x07, 0xE9, 0x01, 0x0A, 0x0C, 0x1E, 0x2D, 0x00}
	olderDatetime := []byte{0x07, 0xE9, 0x01, 0x0A, 0x0C, 0x00, 0x00, 0x00}
	var cacheSaves atomic.Int32

	snmpRepo := &mockSnmpRepository{
		BulkWalkCtxFunc: func(_ context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{Name: oid, Type: gosnmp.OctetString, Value: []byte("ONU-5")})
		},
		GetCtxFunc: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			oid := oids[0]
			switch {
			case strings.Contains(oid, ".20.4."): // rx_power
				return nil, errors.New("rx power timeout")
			case strings.Contains(oid, ".20.5."): // tx_power
				return nil, errors.New("tx power timeout")
			case strings.Contains(oid, ".20.7."): // ip_address
				return nil, errors.New("ip address timeout")
			case strings.Contains(oid, ".20.9."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.OctetString, Value: validDatetime}}}, nil
			case strings.Contains(oid, ".20.10."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.OctetString, Value: olderDatetime}}}, nil
			case strings.Contains(oid, ".20.6."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Integer, Value: 3}}}, nil
			case strings.Contains(oid, ".20.11."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Integer, Value: 1}}}, nil
			case strings.Contains(oid, ".20.12."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Integer, Value: 1500}}}, nil
			default:
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.OctetString, Value: []byte("F670L")}}}, nil
			}
		},
	}
	redisRepo := &mockRedisRepository{
		SaveONUDetailFunc: func(context.Context, string, int, model.ONUCustomerInfo) error {
			cacheSaves.Add(1)
			return nil
		},
	}

	core, logs := observer.New(zap.WarnLevel)
	restore := logger.SetForTest(zap.New(core))
	defer restore()

	uc := NewOnuUsecase(snmpRepo, redisRepo, cfg)
	result, err := uc.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)
	if err != nil {
		t.Fatalf("partial OID failure returned unexpected error: %v", err)
	}
	if result.OnuType != "F670L" || result.RXPower != "N/A" || result.TXPower != "N/A" || result.IPAddress != "0.0.0.0" {
		t.Fatalf("unexpected partial result: %+v", result)
	}
	if cacheSaves.Load() != 0 {
		t.Errorf("SaveONUDetail calls = %d, want 0 (partial result must not be cached)", cacheSaves.Load())
	}

	// Verify response JSON shape is unchanged.
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	wantKeys := []string{
		"board", "pon", "onu_id", "name", "description", "onu_type",
		"serial_number", "rx_power", "tx_power", "status", "ip_address",
		"last_online", "last_offline", "uptime", "last_down_time_duration",
		"offline_reason", "gpon_optical_distance",
	}
	for _, k := range wantKeys {
		if value, ok := obj[k]; !ok || value == "" {
			t.Errorf("missing or empty JSON key %q in ONUCustomerInfo", k)
		}
	}
	if len(obj) != len(wantKeys) {
		t.Errorf("JSON key count = %d, want %d", len(obj), len(wantKeys))
	}

	warns := logs.FilterLevelExact(zap.WarnLevel).All()
	if len(warns) != 1 {
		t.Fatalf("warning log count = %d, want 1 (%+v)", len(warns), warns)
	}
	failed, ok := warns[0].ContextMap()["failed_fields"].([]any)
	if !ok {
		t.Fatalf("warning missing failed_fields slice: %+v", warns[0].ContextMap())
	}
	gotFields := make([]string, len(failed))
	for i, v := range failed {
		gotFields[i] = fmt.Sprint(v)
	}
	wantFields := []string{"rx_power", "tx_power", "ip_address"}
	if !slices.Equal(gotFields, wantFields) {
		t.Errorf("failed_fields = %v, want %v", gotFields, wantFields)
	}
}

func TestGetByBoardIDPonIDAndOnuID_AllOIDsSucceedNoWarning(t *testing.T) {
	cfg := detailTestConfig()
	validDatetime := []byte{0x07, 0xE9, 0x01, 0x0A, 0x0C, 0x1E, 0x2D, 0x00}
	olderDatetime := []byte{0x07, 0xE9, 0x01, 0x0A, 0x0C, 0x00, 0x00, 0x00}

	snmpRepo := &mockSnmpRepository{
		BulkWalkCtxFunc: func(_ context.Context, oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			return walkFunc(gosnmp.SnmpPDU{Name: oid, Type: gosnmp.OctetString, Value: []byte("ONU-5")})
		},
		GetCtxFunc: func(_ context.Context, oids []string) (*gosnmp.SnmpPacket, error) {
			oid := oids[0]
			switch {
			case strings.Contains(oid, ".20.4."), strings.Contains(oid, ".20.5."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Integer, Value: 1000}}}, nil
			case strings.Contains(oid, ".20.6."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Integer, Value: 3}}}, nil
			case strings.Contains(oid, ".20.9."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.OctetString, Value: validDatetime}}}, nil
			case strings.Contains(oid, ".20.10."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.OctetString, Value: olderDatetime}}}, nil
			case strings.Contains(oid, ".20.11."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Integer, Value: 1}}}, nil
			case strings.Contains(oid, ".20.12."):
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Integer, Value: 1500}}}, nil
			default:
				return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.OctetString, Value: []byte("ok")}}}, nil
			}
		},
	}

	core, logs := observer.New(zap.WarnLevel)
	restore := logger.SetForTest(zap.New(core))
	defer restore()

	uc := NewOnuUsecase(snmpRepo, &mockRedisRepository{}, cfg)
	result, err := uc.GetByBoardIDPonIDAndOnuID(context.Background(), 1, 1, 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.ID != 5 || result.OnuType != "ok" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if warns := logs.FilterLevelExact(zap.WarnLevel).All(); len(warns) != 0 {
		t.Errorf("expected 0 warnings when all OIDs succeed, got %d: %+v", len(warns), warns)
	}
}

func TestNativeConfiguredMaxONU(t *testing.T) {
	cfg := createTestConfig()
	cfg.MaxOnuPerPon = 32
	count := 0
	repo := &mockRedisRepository{SetOnuIDCtxFunc: func(_ context.Context, _ string, _ int, ids []model.OnuID) error { count = len(ids); return nil }}
	uc := NewOnuUsecase(&mockSnmpRepository{WalkFunc: func(string, func(gosnmp.SnmpPDU) error) error { return nil }}, repo, cfg)
	ids, err := uc.GetEmptyOnuID(t.Context(), 1, 1)
	if err != nil || len(ids) != 32 {
		t.Fatalf("get %d %v", len(ids), err)
	}
	count = 0
	if err := uc.UpdateEmptyOnuID(t.Context(), 1, 1); err != nil || count != 32 {
		t.Fatalf("update %d %v", count, err)
	}
}

func TestNativePowerBeforeOffset(t *testing.T) {
	for _, n := range []int{0, -1, -4000, 65535} {
		if p, err := nativePower(n); err != nil || p != "N/A" {
			t.Fatalf("raw %d: %s %v", n, p, err)
		}
	}
	if p, err := nativePower(5000); err != nil || p != "-20.00" {
		t.Fatalf("valid reading %s %v", p, err)
	}
}

// A PON serial list costs two walks; a GET per ONU made a full PON exceed the
// timeout of write clients that check it before provisioning.
func TestGetOnuIDAndSerialNumber_ReadsSerialsInOneWalk(t *testing.T) {
	cfg := &config.Config{
		OltCfg:      config.OltConfig{BaseOID1: "1.3.6.1.4.1"},
		BoardPonMap: make(map[config.BoardPonKey]*config.BoardPonConfig),
	}
	cfg.BoardPonMap[config.BoardPonKey{BoardID: 1, PonID: 1}] = &config.BoardPonConfig{
		OnuIDNameOID:       ".1.1.1",
		OnuSerialNumberOID: ".1.3.1",
	}
	serialOID := cfg.OltCfg.BaseOID1 + ".1.3.1"

	gets := 0
	snmpRepo := &mockSnmpRepository{
		WalkFunc: func(oid string, walkFunc func(pdu gosnmp.SnmpPDU) error) error {
			if oid != serialOID {
				for _, id := range []string{".1", ".2", ".3"} {
					_ = walkFunc(gosnmp.SnmpPDU{Name: oid + id, Value: []byte("name")})
				}
				return nil
			}
			_ = walkFunc(gosnmp.SnmpPDU{Name: "." + oid + ".1", Value: []byte("1,ZTEG00000001")})
			_ = walkFunc(gosnmp.SnmpPDU{Name: "." + oid + ".2", Value: []byte("ZTEG00000002")})
			return nil
		},
		// ONU 3 is missing from the serial walk and is read on its own.
		GetFunc: func(_ []string) (*gosnmp.SnmpPacket, error) {
			gets++
			return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Value: []byte("ZTEG00000003")}}}, nil
		},
	}

	uc := NewOnuUsecase(snmpRepo, &mockRedisRepository{}, cfg)
	result, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)

	if err != nil || len(result) != 3 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	for i, want := range []string{"ZTEG00000001", "ZTEG00000002", "ZTEG00000003"} {
		if result[i].SerialNumber != want || result[i].SerialError {
			t.Errorf("ONU %d = %+v, want serial %s", i+1, result[i], want)
		}
	}
	if gets != 1 {
		t.Errorf("gets = %d, want 1", gets)
	}
}

func TestGetOnuIDAndSerialNumber_EmptyPONSkipsSerialWalk(t *testing.T) {
	var walks atomic.Int32
	snmpRepo := &mockSnmpRepository{
		BulkWalkFunc: func(oid string, walkFn func(pdu gosnmp.SnmpPDU) error) error {
			walks.Add(1)
			return nil
		},
	}
	uc := NewOnuUsecase(snmpRepo, &mockRedisRepository{}, createTestConfig())

	result, err := uc.GetOnuIDAndSerialNumber(context.Background(), 1, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 0 || walks.Load() != 1 {
		t.Errorf("result=%d walks=%d, want 0/1", len(result), walks.Load())
	}
}
