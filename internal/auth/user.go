package auth

import (
	"errors"
	"fmt"
	"unicode"

	"prerender-shield/internal/redis"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// ValidatePasswordStrength 校验密码强度：至少6位，包含字母和数字
func ValidatePasswordStrength(password string) error {
	if len(password) < 6 {
		return fmt.Errorf("password must be at least 6 characters")
	}
	var hasLetter, hasDigit bool
	for _, c := range password {
		if unicode.IsLetter(c) {
			hasLetter = true
		}
		if unicode.IsDigit(c) {
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return fmt.Errorf("password must contain both letters and digits")
	}
	return nil
}

var (
	// 错误定义
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUserExists         = errors.New("user already exists")
)

// User 用户信息
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Password string `json:"password"` // 存储加密后的密码
	// Role 角色（SL-81/82）：admin | operator | viewer；空视为 admin（兼容旧数据）
	Role     string `json:"role,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// 角色常量
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// NormalizeRole 归一化角色（非法值回落 viewer，空值兼容为 admin）
func NormalizeRole(role string) string {
	switch role {
	case "":
		return RoleAdmin
	case RoleAdmin, RoleOperator, RoleViewer:
		return role
	default:
		return RoleViewer
	}
}

// lastUserManager 供 JWT 中间件解析用户角色（多管理实例场景以最后创建者为准）
var lastUserManager *UserManager

// UserManager 用户管理器
type UserManager struct {
	// 移除内存缓存，直接从Redis读取数据
	redisClient *redis.Client
}

// NewUserManager 创建用户管理器
func NewUserManager(_ string, redisClient *redis.Client) *UserManager {
	m := &UserManager{
		redisClient: redisClient,
	}
	lastUserManager = m
	return m
}

// RoleForUsername 按用户名解析角色（用户不存在时返回空串）
func RoleForUsername(username string) string {
	if lastUserManager == nil || username == "" {
		return ""
	}
	u, err := lastUserManager.GetUserByUsername(username)
	if err != nil || u == nil {
		return ""
	}
	return NormalizeRole(u.Role)
}

// CreateUser 创建用户
// P0-23: 解除单管理员限制，允许多用户 (与 CHANGELOG v3.0.0 中声明的 RBAC 系统一致)
func (m *UserManager) CreateUser(username, password string) (*User, error) {
	return m.CreateUserWithRole(username, password, RoleAdmin)
}

// CreateUserWithRole 创建指定角色的用户（SL-81/82）
func (m *UserManager) CreateUserWithRole(username, password, role string) (*User, error) {
	if err := ValidatePasswordStrength(password); err != nil {
		return nil, err
	}
	role = NormalizeRole(role)

	// P0-23: 检查用户名是否已存在，而非限制总数
	if m.redisClient != nil {
		existingID, err := m.redisClient.GetUserByUsername(username)
		if err == nil && existingID != "" {
			return nil, ErrUserExists
		}
	}

	// 生成用户ID
	userID := uuid.New().String()

	// 加密密码
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	// 创建用户
	user := &User{
		ID:       userID,
		Username: username,
		Password: string(hashedPassword),
		Role:     role,
	}

	// 直接保存用户到Redis
	if m.redisClient != nil {
		userMap := map[string]interface{}{
			"id":       user.ID,
			"username": user.Username,
			"password": user.Password,
			"role":     user.Role,
			// 首次创建的账号密码是用户自行设置的，非系统预置默认密码，
			// 标记为已修改，避免登录时误弹「请修改默认密码」强制提示
			"password_changed": "true",
		}
		if err := m.redisClient.SaveUser(user.ID, userMap); err != nil {
			return nil, err
		}
	}

	return user, nil
}

// GetUserByUsername 通过用户名获取用户
func (m *UserManager) GetUserByUsername(username string) (*User, error) {
	// 直接从Redis中获取用户数据
	if m.redisClient == nil {
		return nil, ErrUserNotFound
	}

	// 通过用户名获取用户ID
	userID, err := m.redisClient.GetUserByUsername(username)
	if err != nil || userID == "" {
		return nil, ErrUserNotFound
	}

	// 通过用户ID获取用户数据
	userData, err := m.redisClient.GetUser(userID)
	if err != nil || len(userData) == 0 {
		return nil, ErrUserNotFound
	}

	// 创建用户对象
	user := &User{
		ID:       userData["id"],
		Username: userData["username"],
		Password: userData["password"],
		Role:     NormalizeRole(userData["role"]),
		Disabled: userData["disabled"] == "true",
	}

	return user, nil
}

// AuthenticateUser 验证用户身份
func (m *UserManager) AuthenticateUser(username, password string) (*User, error) {
	// 获取用户
	user, err := m.GetUserByUsername(username)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	if user.Disabled {
		return nil, ErrInvalidCredentials
	}

	// 验证密码
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		// 密码验证失败，返回错误
		return nil, ErrInvalidCredentials
	}

	return user, nil
}

// IsDefaultPassword 检查用户是否仍在使用默认密码
func (m *UserManager) IsDefaultPassword(userID string) bool {
	if m.redisClient == nil {
		return false
	}
	key := fmt.Sprintf("user:%s", userID)
	val, err := m.redisClient.HashGet(key, "password_changed")
	if err != nil || val == "" {
		return true
	}
	return val != "true"
}

// ChangePassword 修改用户密码
func (m *UserManager) ChangePassword(userID, oldPassword, newPassword string) error {
	if err := ValidatePasswordStrength(newPassword); err != nil {
		return err
	}

	user, err := m.GetUserByID(userID)
	if err != nil {
		return ErrUserNotFound
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(oldPassword)); err != nil {
		return ErrInvalidCredentials
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	key := fmt.Sprintf("user:%s", userID)
	if err := m.redisClient.HashSet(key, "password", string(hashedPassword)); err != nil {
		return err
	}
	if err := m.redisClient.HashSet(key, "password_changed", "true"); err != nil {
		return err
	}

	return nil
}

// GetUserByID 通过用户ID获取用户
func (m *UserManager) GetUserByID(userID string) (*User, error) {
	if m.redisClient == nil {
		return nil, ErrUserNotFound
	}
	userData, err := m.redisClient.GetUser(userID)
	if err != nil || len(userData) == 0 {
		return nil, ErrUserNotFound
	}
	return &User{
		ID:       userData["id"],
		Username: userData["username"],
		Password: userData["password"],
		Role:     NormalizeRole(userData["role"]),
		Disabled: userData["disabled"] == "true",
	}, nil
}

// ListUsers 列出全部用户（脱敏：不返回密码哈希）（SL-81）
func (m *UserManager) ListUsers() ([]User, error) {
	if m.redisClient == nil {
		return []User{}, nil
	}
	ids, err := m.redisClient.GetAllUsers()
	if err != nil {
		return nil, err
	}
	out := make([]User, 0, len(ids))
	for _, id := range ids {
		u, err := m.GetUserByID(id)
		if err != nil || u == nil {
			continue
		}
		u.Password = ""
		out = append(out, *u)
	}
	return out, nil
}

// UpdateUserRole 修改用户角色 / 启停状态（SL-82）
func (m *UserManager) UpdateUserRole(userID, role string, disabled *bool) error {
	u, err := m.GetUserByID(userID)
	if err != nil {
		return ErrUserNotFound
	}
	key := fmt.Sprintf("user:%s", userID)
	if role != "" {
		if err := m.redisClient.HashSet(key, "role", NormalizeRole(role)); err != nil {
			return err
		}
	}
	if disabled != nil {
		val := "false"
		if *disabled {
			val = "true"
		}
		if err := m.redisClient.HashSet(key, "disabled", val); err != nil {
			return err
		}
	}
	_ = u
	return nil
}

// DeleteUser 删除用户（不允许删除最后一个管理员由控制器校验）
func (m *UserManager) DeleteUser(userID string) error {
	if m.redisClient == nil {
		return ErrUserNotFound
	}
	user, err := m.GetUserByID(userID)
	if err != nil {
		return ErrUserNotFound
	}
	return m.redisClient.DeleteUser(userID, user.Username)
}

// CountAdmins 统计启用中的管理员数量
func (m *UserManager) CountAdmins() int {
	users, err := m.ListUsers()
	if err != nil {
		return 0
	}
	n := 0
	for _, u := range users {
		if u.Role == RoleAdmin && !u.Disabled {
			n++
		}
	}
	return n
}

// IsFirstRun 检查是否是首次运行（没有用户）
func (m *UserManager) IsFirstRun() bool {
	// 直接检查Redis中是否存在用户数据
	if m.redisClient != nil {
		// 获取所有用户ID
		userIDs, err := m.redisClient.GetAllUsers()
		if err == nil && len(userIDs) > 0 {
			// Redis中有用户数据，不是首次运行
			return false
		}
	}

	// Redis中没有用户数据，或者Redis不可用，返回首次运行
	return true
}
