package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/crypto/bcrypt"
)

type User struct {
	ID          string
	Username    string
	DisplayName string
	Role        string
	ClassIDs    []string
	// PhotoKey adalah kunci objek S3 foto profil (kosong = belum ada foto).
	PhotoKey string
}

type userDoc struct {
	ID           string    `bson:"_id"`
	Username     string    `bson:"username"`
	DisplayName  string    `bson:"display_name"`
	Role         string    `bson:"role"`
	PasswordHash []byte    `bson:"password_hash"`
	Active       bool      `bson:"active"`
	ClassIDs     []string  `bson:"class_ids"`
	CreatedAt    time.Time `bson:"created_at"`
	NIDN         string    `bson:"nidn,omitempty"`
	Email        string    `bson:"email,omitempty"`
	Phone        string    `bson:"phone,omitempty"`
	PhotoKey     string    `bson:"photo_key,omitempty"`
	UpdatedAt    time.Time `bson:"updated_at,omitempty"`
}

var ErrInvalidCredentials = errors.New("invalid username or password")
var ErrUserExists = errors.New("username already exists")
var dummyPasswordHash, _ = bcrypt.GenerateFromPassword([]byte("timing-equalization-password"), bcrypt.DefaultCost)

// MinPasswordLength adalah panjang minimal password akun staf.
const MinPasswordLength = 12
const MaxPasswordLength = 72

func (db *Database) CreateUser(ctx context.Context, username, password, displayName, role string, classIDs []string) error {
	username = strings.TrimSpace(username)
	if username == "" || len(password) < MinPasswordLength || strings.TrimSpace(displayName) == "" {
		return fmt.Errorf("username/display name required and password must be at least %d characters", MinPasswordLength)
	}
	if role != "administrator" && role != "dosen" {
		return errors.New("unsupported staff role")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	id, err := newID()
	if err != nil {
		return fmt.Errorf("generate user id: %w", err)
	}

	doc := userDoc{
		ID:           id,
		Username:     username,
		DisplayName:  displayName,
		Role:         role,
		PasswordHash: hash,
		Active:       true,
		ClassIDs:     classIDs,
		CreatedAt:    time.Now().UTC(),
	}

	_, err = db.Collection("users").InsertOne(ctx, doc)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return ErrUserExists
		}
		return err
	}
	return nil
}

func (db *Database) EnsureUser(ctx context.Context, username, password, displayName, role string, classIDs []string) error {
	username = strings.TrimSpace(username)
	filter := bson.M{"username": bson.M{"$regex": "^" + regexp.QuoteMeta(username) + "$", "$options": "i"}}
	count, err := db.Collection("users").CountDocuments(ctx, filter)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	return db.CreateUser(ctx, username, password, displayName, role, classIDs)
}

func (db *Database) AuthenticateUser(ctx context.Context, username, password string) (User, error) {
	username = strings.TrimSpace(username)
	filter := bson.M{"username": bson.M{"$regex": "^" + regexp.QuoteMeta(username) + "$", "$options": "i"}}
	var doc userDoc
	err := db.Collection("users").FindOne(ctx, filter).Decode(&doc)
	if err != nil {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return User{}, ErrInvalidCredentials
	}
	if !doc.Active || bcrypt.CompareHashAndPassword(doc.PasswordHash, []byte(password)) != nil {
		return User{}, ErrInvalidCredentials
	}
	return User{
		ID:          doc.ID,
		Username:    doc.Username,
		DisplayName: doc.DisplayName,
		Role:        doc.Role,
		ClassIDs:    doc.ClassIDs,
		PhotoKey:    doc.PhotoKey,
	}, nil
}

func (db *Database) UserByID(ctx context.Context, id string) (User, error) {
	var doc userDoc
	err := db.Collection("users").FindOne(ctx, bson.M{"_id": id}).Decode(&doc)
	if err != nil {
		return User{}, err
	}
	if !doc.Active {
		return User{}, mongo.ErrNoDocuments
	}
	return User{
		ID:          doc.ID,
		Username:    doc.Username,
		DisplayName: doc.DisplayName,
		Role:        doc.Role,
		ClassIDs:    doc.ClassIDs,
		PhotoKey:    doc.PhotoKey,
	}, nil
}

func (db *Database) CountUsersByRole(ctx context.Context, role string) (int, error) {
	count, err := db.Collection("users").CountDocuments(ctx, bson.M{
		"role":   role,
		"active": true,
	})
	return int(count), err
}

// StaffSummary adalah ringkasan akun staf untuk halaman pengelolaan akun
// (tanpa hash password).
type StaffSummary struct {
	ID          string
	Username    string
	DisplayName string
	Role        string
	Active      bool
	ClassIDs    []string
	CreatedAt   time.Time
	PhotoKey    string
}

// ListStaff mengembalikan semua akun staf, administrator lebih dulu lalu akun
// terbaru agar akun yang baru dibuat langsung terlihat.
func (db *Database) ListStaff(ctx context.Context) ([]StaffSummary, error) {
	cursor, err := db.Collection("users").Find(ctx, bson.M{},
		options.Find().SetSort(bson.D{
			{Key: "role", Value: 1},
			{Key: "created_at", Value: -1},
			{Key: "username", Value: 1},
		}).
			SetProjection(bson.M{"password_hash": 0}))
	if err != nil {
		return nil, err
	}
	var docs []userDoc
	if err := cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	result := make([]StaffSummary, 0, len(docs))
	for _, doc := range docs {
		result = append(result, StaffSummary{
			ID: doc.ID, Username: doc.Username, DisplayName: doc.DisplayName, Role: doc.Role,
			Active: doc.Active, ClassIDs: doc.ClassIDs, CreatedAt: doc.CreatedAt, PhotoKey: doc.PhotoKey,
		})
	}
	return result, nil
}

// UsernameTaken memeriksa username tanpa membedakan huruf besar/kecil
// (login juga tidak membedakannya).
func (db *Database) UsernameTaken(ctx context.Context, username string) (bool, error) {
	filter := bson.M{"username": bson.M{"$regex": "^" + regexp.QuoteMeta(strings.TrimSpace(username)) + "$", "$options": "i"}}
	count, err := db.Collection("users").CountDocuments(ctx, filter)
	return count > 0, err
}

// UserRole mengembalikan role akun dengan ID tersebut.
func (db *Database) UserRole(ctx context.Context, id string) (string, error) {
	var doc struct {
		Role string `bson:"role"`
	}
	err := db.Collection("users").FindOne(ctx, bson.M{"_id": id}).Decode(&doc)
	return doc.Role, err
}

// DeleteUser menghapus akun berdasarkan ID. Sesi akun itu otomatis tidak
// berlaku lagi karena RequireSession memuat ulang user dari database.
func (db *Database) DeleteUser(ctx context.Context, id string) (bool, error) {
	result, err := db.Collection("users").DeleteOne(ctx, bson.M{"_id": id})
	if err != nil {
		return false, err
	}
	return result.DeletedCount > 0, nil
}

func newID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes[:]), nil
}

// Profile adalah data profil akun staf yang dapat dikelola pemiliknya.
type Profile struct {
	ID          string
	Username    string
	DisplayName string
	Role        string
	ClassIDs    []string
	NIDN        string
	Email       string
	Phone       string
	PhotoKey    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ProfileUpdate berisi field profil yang boleh diubah pemilik akun.
type ProfileUpdate struct {
	DisplayName string
	NIDN        string
	Email       string
	Phone       string
}

// ErrWrongPassword dipakai ChangePassword bila password lama salah.
var ErrWrongPassword = errors.New("current password is wrong")

// UserProfile memuat profil akun aktif (tanpa hash password).
func (db *Database) UserProfile(ctx context.Context, id string) (Profile, error) {
	var doc userDoc
	err := db.Collection("users").FindOne(ctx, bson.M{"_id": id, "active": true},
		options.FindOne().SetProjection(bson.M{"password_hash": 0})).Decode(&doc)
	if err != nil {
		return Profile{}, err
	}
	return Profile{
		ID: doc.ID, Username: doc.Username, DisplayName: doc.DisplayName, Role: doc.Role,
		ClassIDs: doc.ClassIDs, NIDN: doc.NIDN, Email: doc.Email, Phone: doc.Phone,
		PhotoKey: doc.PhotoKey, CreatedAt: doc.CreatedAt, UpdatedAt: doc.UpdatedAt,
	}, nil
}

// UpdateProfile menyimpan field profil. Field opsional yang kosong dihapus
// dari dokumen. Validasi isi ada di api.UpdateProfile.
func (db *Database) UpdateProfile(ctx context.Context, id string, update ProfileUpdate) error {
	set := bson.M{"display_name": update.DisplayName, "updated_at": time.Now().UTC()}
	unset := bson.M{}
	for field, value := range map[string]string{"nidn": update.NIDN, "email": update.Email, "phone": update.Phone} {
		if value == "" {
			unset[field] = ""
		} else {
			set[field] = value
		}
	}
	change := bson.M{"$set": set}
	if len(unset) > 0 {
		change["$unset"] = unset
	}
	result, err := db.Collection("users").UpdateOne(ctx, bson.M{"_id": id, "active": true}, change)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return nil
}

// SetPhotoKey mengganti kunci foto profil (kosong = hapus) dan mengembalikan
// kunci sebelumnya agar objek lamanya bisa dihapus dari S3.
func (db *Database) SetPhotoKey(ctx context.Context, id, key string) (string, error) {
	change := bson.M{"$set": bson.M{"photo_key": key, "updated_at": time.Now().UTC()}}
	if key == "" {
		change = bson.M{"$unset": bson.M{"photo_key": ""}, "$set": bson.M{"updated_at": time.Now().UTC()}}
	}
	var before struct {
		PhotoKey string `bson:"photo_key"`
	}
	err := db.Collection("users").FindOneAndUpdate(ctx, bson.M{"_id": id, "active": true}, change,
		options.FindOneAndUpdate().SetReturnDocument(options.Before).SetProjection(bson.M{"photo_key": 1})).Decode(&before)
	if err != nil {
		return "", err
	}
	return before.PhotoKey, nil
}

// UserIDByPhotoKey mengembalikan pemilik foto profil (untuk otorisasi foto).
func (db *Database) UserIDByPhotoKey(ctx context.Context, key string) (string, error) {
	var doc struct {
		ID string `bson:"_id"`
	}
	err := db.Collection("users").FindOne(ctx, bson.M{"photo_key": key, "active": true},
		options.FindOne().SetProjection(bson.M{"_id": 1})).Decode(&doc)
	return doc.ID, err
}

// ChangePassword mengganti password setelah memverifikasi password lama.
func (db *Database) ChangePassword(ctx context.Context, id, current, next string) error {
	if len(next) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	var doc userDoc
	if err := db.Collection("users").FindOne(ctx, bson.M{"_id": id, "active": true}).Decode(&doc); err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword(doc.PasswordHash, []byte(current)) != nil {
		return ErrWrongPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	_, err = db.Collection("users").UpdateOne(ctx, bson.M{"_id": id},
		bson.M{"$set": bson.M{"password_hash": hash, "updated_at": time.Now().UTC()}})
	return err
}
