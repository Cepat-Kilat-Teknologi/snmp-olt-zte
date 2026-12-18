package repository

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"

	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

var jsonMarshal = json.Marshal

// OnuRedisRepositoryInterface is an interface that represents the auth's repository contract
// It defines the methods for interacting with Redis related to ONU data.
type OnuRedisRepositoryInterface interface {
	GetOnuIDCtx(ctx context.Context, key string) ([]model.OnuID, error)                                      // Get ONU IDs from Redis
	SetOnuIDCtx(ctx context.Context, key string, seconds int, onuID []model.OnuID) error                     // Set ONU IDs to Redis with expiration
	DeleteOnuIDCtx(ctx context.Context, key string) error                                                    // Delete ONU IDs from Redis
	SaveONUInfoList(ctx context.Context, key string, seconds int, onuInfoList []model.ONUInfoPerBoard) error // Save the list of ONU info to Redis
	GetONUInfoList(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error)                         // Get the list of ONU info from Redis
	GetOnlyOnuIDCtx(ctx context.Context, key string) ([]model.OnuOnlyID, error)                              // Get only ONU IDs from Redis
	SaveOnlyOnuIDCtx(ctx context.Context, key string, seconds int, onuID []model.OnuOnlyID) error            // Save only ONU IDs to Redis
	Delete(ctx context.Context, key string) error                                                            // Delete any key from Redis
	GetTTL(ctx context.Context, key string) (time.Duration, error)                                           // Get TTL for a key
	SaveONUDetail(ctx context.Context, key string, seconds int, detail model.ONUCustomerInfo) error          // Save ONU detail to Redis
	GetONUDetail(ctx context.Context, key string) (*model.ONUCustomerInfo, error)                            // Get ONU detail from Redis
	SaveONUSerialList(ctx context.Context, key string, seconds int, list []model.OnuSerialNumber) error      // Save ONU serial number list to Redis
	GetONUSerialList(ctx context.Context, key string) ([]model.OnuSerialNumber, error)                       // Get ONU serial number list from Redis
}

// Auth redis repository
// onuRedisRepo implements OnuRedisRepositoryInterface
type onuRedisRepo struct {
	redisClient *redis.Client // Redis client instance
}

// NewOnuRedisRepo will create an object that represents the auth repository
func NewOnuRedisRepo(redisClient *redis.Client) OnuRedisRepositoryInterface { // Constructor for OnuRedisRepository
	return &onuRedisRepo{redisClient} // Return a new instance with an injected client
}

// GetOnuIDCtx is a method to get onu id from redis
func (r *onuRedisRepo) GetOnuIDCtx(ctx context.Context, key string) ([]model.OnuID, error) {
	onuBytes, err := r.redisClient.Get(ctx, key).Bytes() // Get value as bytes from Redis using a key

	// Check for error
	if err != nil {
		// Cache miss is normal behavior, not an error - log as debug only
		logger.WithRequestID(ctx).Debug("cache_miss_key_not_found", zap.String("key", key))
		return nil, apperrors.NewRedisError("Get", err) // Return wrapped Redis error
	}

	var onuID []model.OnuID                                  // Variable to hold the result
	if err := json.Unmarshal(onuBytes, &onuID); err != nil { // Unmarshal JSON bytes into onuID slice
		logger.WithRequestID(ctx).Error("failed_to_unmarshal_onu_id", zap.Error(err))
		return nil, apperrors.NewInternalError("failed to unmarshal onu id", err) // Return wrapped internal error
	}

	return onuID, nil // Return the result and nil error
}

// SetOnuIDCtx is a method to set onu id to redis
func (r *onuRedisRepo) SetOnuIDCtx(ctx context.Context, key string, seconds int, onuID []model.OnuID) error {
	// Marshal onuID slice to JSON bytes
	// Note: json.Marshal cannot fail for model.OnuID (only contains int fields)
	onuBytes, _ := json.Marshal(onuID)

	// Set the key in Redis with the marshaled bytes and expiration time
	if err := r.setCache(ctx, key, onuBytes, seconds); err != nil {
		logger.WithRequestID(ctx).Error("failed_to_set_onu_id_to_redis", zap.Error(err), zap.String("key", key))
		return apperrors.NewRedisError("Set", err) // Return wrapped Redis error
	}

	return nil // Return nil on success
}

// DeleteOnuIDCtx is a method to delete onu id from redis
func (r *onuRedisRepo) DeleteOnuIDCtx(ctx context.Context, key string) error {
	if err := r.redisClient.Del(ctx, key).Err(); err != nil { // Delete key from Redis
		logger.WithRequestID(ctx).Error("failed_to_delete_onu_id_from_redis", zap.Error(err), zap.String("key", key))
		return apperrors.NewRedisError("Del", err) // Return wrapped Redis error
	}

	return nil // Return nil on success
}

// SaveONUInfoList is a method to save one info list to redis
func (r *onuRedisRepo) SaveONUInfoList(
	ctx context.Context, key string, seconds int, onuInfoList []model.ONUInfoPerBoard,
) error {
	// Marshal list to JSON bytes
	// Note: json.Marshal cannot fail for model.ONUInfoPerBoard (only contains int/string fields)
	onuBytes, _ := json.Marshal(onuInfoList)

	// Set key in Redis with expiration
	if err := r.setCache(ctx, key, onuBytes, seconds); err != nil {
		logger.WithRequestID(ctx).Error("failed_to_set_onu_info_list_to_redis", zap.Error(err), zap.String("key", key))
		return apperrors.NewRedisError("Set", err) // Return wrapped Redis error
	}

	return nil // Return nil on success
}

// GetONUInfoList is a method to get one info list from redis
func (r *onuRedisRepo) GetONUInfoList(ctx context.Context, key string) ([]model.ONUInfoPerBoard, error) {
	onuBytes, err := r.redisClient.Get(ctx, key).Bytes() // Get value as bytes from Redis
	if err != nil {                                      // Check for error
		// Cache miss is normal behavior, not an error - log as debug only
		logger.WithRequestID(ctx).Debug("cache_miss_key_not_found", zap.String("key", key))
		return nil, apperrors.NewRedisError("Get", err) // Return wrapped Redis error
	}

	var onuInfoList []model.ONUInfoPerBoard                        // Variable to hold a result
	if err := json.Unmarshal(onuBytes, &onuInfoList); err != nil { // Unmarshal JSON to struct
		logger.WithRequestID(ctx).Error("failed_to_unmarshal_onu_info_list", zap.Error(err))
		return nil, apperrors.NewInternalError("failed to unmarshal onu info list", err) // Return wrapped internal error
	}

	return onuInfoList, nil // Return result
}

// GetOnlyOnuIDCtx is a method to get only onu id from redis
func (r *onuRedisRepo) GetOnlyOnuIDCtx(ctx context.Context, key string) ([]model.OnuOnlyID, error) {
	onuBytes, err := r.redisClient.Get(ctx, key).Bytes() // Get value as bytes from Redis
	if err != nil {                                      // Check for error
		// Cache miss is normal behavior, not an error - log as debug only
		logger.WithRequestID(ctx).Debug("cache_miss_key_not_found", zap.String("key", key))
		return nil, apperrors.NewRedisError("Get", err) // Return wrapped Redis error
	}

	var onuID []model.OnuOnlyID                              // Variable to hold a result
	if err := json.Unmarshal(onuBytes, &onuID); err != nil { // Unmarshal JSON
		logger.WithRequestID(ctx).Error("failed_to_unmarshal_onu_id", zap.Error(err))
		return nil, apperrors.NewInternalError("failed to unmarshal onu id", err) // Return wrapped internal error
	}

	return onuID, nil // Return result
}

// SaveOnlyOnuIDCtx is a method to save only onu id to redis
func (r *onuRedisRepo) SaveOnlyOnuIDCtx(ctx context.Context, key string, seconds int, onuID []model.OnuOnlyID) error {
	// Marshal struct to JSON
	// Note: json.Marshal cannot fail for model.OnuOnlyID (only contains int field)
	onuBytes, _ := json.Marshal(onuID)

	// Set key in Redis with expiration
	if err := r.setCache(ctx, key, onuBytes, seconds); err != nil {
		logger.WithRequestID(ctx).Error("failed_to_set_onu_id_to_redis", zap.Error(err), zap.String("key", key))
		return apperrors.NewRedisError("Set", err) // Return wrapped Redis error
	}

	return nil // Return nil
}

// Delete is a method to delete any key from redis
func (r *onuRedisRepo) Delete(ctx context.Context, key string) error {
	// Delete key from Redis
	result, err := r.redisClient.Del(ctx, key).Result()
	if err != nil {
		logger.WithRequestID(ctx).Error("failed_to_delete_key_from_redis", zap.Error(err), zap.String("key", key))
		return apperrors.NewRedisError("Delete", err)
	}

	// Log result
	if result == 0 {
		logger.WithRequestID(ctx).Warn("key_not_found_in_redis", zap.String("key", key))
	} else {
		logger.WithRequestID(ctx).Info("successfully_deleted_key_from_redis", zap.String("key", key), zap.Int64("deleted_count", result))
	}

	return nil
}

// GetTTL returns the remaining TTL for a key in Redis
func (r *onuRedisRepo) GetTTL(ctx context.Context, key string) (time.Duration, error) {
	return r.redisClient.TTL(ctx, key).Result()
}

// SaveONUDetail saves ONU detail information to Redis with expiration
func (r *onuRedisRepo) SaveONUDetail(ctx context.Context, key string, seconds int, detail model.ONUCustomerInfo) error {
	detailBytes, err := jsonMarshal(detail)
	if err != nil {
		logger.WithRequestID(ctx).Error("failed_to_marshal_onu_detail", zap.Error(err))
		return apperrors.NewInternalError("failed to marshal ONU detail", err)
	}

	// Set key in Redis with expiration
	if err := r.redisClient.Set(ctx, key, detailBytes, time.Second*time.Duration(seconds)).Err(); err != nil {
		logger.WithRequestID(ctx).Error("failed_to_set_onu_detail_to_redis", zap.Error(err), zap.String("key", key))
		return apperrors.NewRedisError("Set", err)
	}

	return nil
}

// GetONUDetail retrieves ONU detail information from Redis
func (r *onuRedisRepo) GetONUDetail(ctx context.Context, key string) (*model.ONUCustomerInfo, error) {
	detailBytes, err := r.redisClient.Get(ctx, key).Bytes()
	if err != nil {
		logger.WithRequestID(ctx).Debug("cache_miss_onu_detail_key_not_found", zap.String("key", key))
		return nil, apperrors.NewRedisError("Get", err)
	}

	var detail model.ONUCustomerInfo
	if err := json.Unmarshal(detailBytes, &detail); err != nil {
		logger.WithRequestID(ctx).Error("failed_to_unmarshal_onu_detail", zap.Error(err))
		return nil, apperrors.NewInternalError("failed to unmarshal ONU detail", err)
	}

	return &detail, nil
}

// SaveONUSerialList saves ONU serial number list to Redis
func (r *onuRedisRepo) SaveONUSerialList(ctx context.Context, key string, seconds int, list []model.OnuSerialNumber) error {
	dataBytes, err := jsonMarshal(list)
	if err != nil {
		logger.WithRequestID(ctx).Error("failed_to_marshal_onu_serial_list", zap.Error(err))
		return apperrors.NewInternalError("failed to marshal ONU serial list", err)
	}
	if err := r.setCache(ctx, key, dataBytes, seconds); err != nil {
		logger.WithRequestID(ctx).Error("failed_to_set_onu_serial_list_to_redis", zap.Error(err), zap.String("key", key))
		return apperrors.NewRedisError("Set", err)
	}
	return nil
}

// GetONUSerialList retrieves ONU serial number list from Redis
func (r *onuRedisRepo) GetONUSerialList(ctx context.Context, key string) ([]model.OnuSerialNumber, error) {
	dataBytes, err := r.redisClient.Get(ctx, key).Bytes()
	if err != nil {
		logger.WithRequestID(ctx).Debug("cache_miss_onu_serial_list_not_found", zap.String("key", key))
		return nil, apperrors.NewRedisError("Get", err)
	}
	var list []model.OnuSerialNumber
	if err := json.Unmarshal(dataBytes, &list); err != nil {
		logger.WithRequestID(ctx).Error("failed_to_unmarshal_onu_serial_list", zap.Error(err))
		return nil, apperrors.NewInternalError("failed to unmarshal ONU serial list", err)
	}
	return list, nil
}

// PonCache coordinates cache fills and invalidation across application replicas.
type PonCache interface {
	BeginPonRead(context.Context, string) (context.Context, string)
	ClearPon(context.Context, string, []string) error
}
type ponRevision struct {
	key, value string
	err        error
}
type revisionKey struct{}

// PonRevision lets local driver caches observe invalidations from other replicas.
func PonRevision(ctx context.Context) string {
	rev, _ := ctx.Value(revisionKey{}).(ponRevision)
	return rev.value
}

// Never reuse a revision after eviction or restart. Concurrent readers agree
// on the first token created for this PON. Missing keys cannot authorize writes.
var beginRevision = redis.NewScript(`
local rev = redis.call("GET", KEYS[1])
if rev then return rev end
redis.call("SET", KEYS[1], ARGV[1])
return ARGV[1]`)

func (r *onuRedisRepo) BeginPonRead(ctx context.Context, key string) (context.Context, string) {
	token := rand.Text()
	value, err := beginRevision.Run(ctx, r.redisClient, []string{key}, token).Text()
	if err != nil {
		value = "redis-unavailable"
	}
	return context.WithValue(ctx, revisionKey{}, ponRevision{key, value, err}), value
}

// ErrCacheSuperseded means a concurrent clear discarded this snapshot.
var ErrCacheSuperseded = errors.New("PON revision changed while fetching data")

type refreshKey struct{}

// WithCacheRefresh fences older in-flight reads when an explicit refresh commits.
func WithCacheRefresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, refreshKey{}, true)
}

var saveCurrent = redis.NewScript(`
if redis.call("GET", KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[4] ~= "" then redis.call("SET",KEYS[1],ARGV[4]) end
if tonumber(ARGV[3]) > 0 then
 redis.call("SET",KEYS[2],ARGV[2],"EX",ARGV[3])
else
 redis.call("SET",KEYS[2],ARGV[2])
end
return 1`)

func (r *onuRedisRepo) setCache(ctx context.Context, key string, data []byte, seconds int) error {
	rev, ok := ctx.Value(revisionKey{}).(ponRevision)
	if !ok {
		return r.redisClient.Set(ctx, key, data, time.Second*time.Duration(seconds)).Err()
	}
	if rev.err != nil {
		return rev.err
	}
	next := ""
	if ctx.Value(refreshKey{}) == true {
		next = rand.Text()
	}
	applied, err := saveCurrent.Run(ctx, r.redisClient, []string{rev.key, key}, rev.value, data, seconds, next).Int()
	if err != nil {
		return err
	}
	if applied != 1 {
		return ErrCacheSuperseded
	}
	return nil
}

// Delete snapshots before rotating the token inside one isolated script.
// A failed rotation leaves the operation visibly failed to the caller.
var clearCurrent = redis.NewScript(`
redis.call("DEL",unpack(KEYS,2))
return redis.call("SET",KEYS[1],ARGV[1])`)

func (r *onuRedisRepo) ClearPon(ctx context.Context, revision string, keys []string) error {
	return clearCurrent.Run(ctx, r.redisClient, append([]string{revision}, keys...), rand.Text()).Err()
}
