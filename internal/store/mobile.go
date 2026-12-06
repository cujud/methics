package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/crypto/bcrypt"
)

const MobileSessionLifetime = 30 * 24 * time.Hour

var ErrInvalidMobilePassword = errors.New("invalid mobile password")

type StudentIdentity struct {
	ID              string
	NIM             string
	Name            string
	ClassID         string
	PasswordVersion string
}

func ValidateMobilePassword(password string) error {
	if utf8.RuneCountInString(password) < MinPasswordLength || len(password) > MaxPasswordLength {
		return fmt.Errorf("%w: must be at least %d characters and at most %d bytes",
			ErrInvalidMobilePassword, MinPasswordLength, MaxPasswordLength)
	}
	return nil
}

func (db *Database) SetStudentMobilePassword(ctx context.Context, nim, password string) error {
	nim = strings.TrimSpace(nim)
	if err := ValidateMobilePassword(password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash student password: %w", err)
	}
	var versionBytes [16]byte
	if _, err := rand.Read(versionBytes[:]); err != nil {
		return fmt.Errorf("generate mobile password version: %w", err)
	}
	passwordVersion := hex.EncodeToString(versionBytes[:])
	var student struct {
		ID string `bson:"_id"`
	}
	if err := db.Collection("students").FindOne(ctx, bson.M{"nim": nim}).Decode(&student); err != nil {
		return err
	}
	updatedAt := time.Now().UTC()
	result, err := db.Collection("students").UpdateOne(ctx, bson.M{"_id": student.ID}, bson.M{
		"$set": bson.M{
			"mobile_password_hash": hash, "mobile_account_updated_at": updatedAt,
			"mobile_password_version": passwordVersion,
		},
	})
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	_, err = db.Collection("mobile_sessions").DeleteMany(ctx, bson.M{"student_id": student.ID})
	return err
}

func (db *Database) DisableStudentMobileAccount(ctx context.Context, nim string) error {
	var student struct {
		ID string `bson:"_id"`
	}
	if err := db.Collection("students").FindOne(ctx, bson.M{"nim": strings.TrimSpace(nim)}).Decode(&student); err != nil {
		return err
	}
	if _, err := db.Collection("students").UpdateOne(ctx, bson.M{"_id": student.ID},
		bson.M{"$unset": bson.M{
			"mobile_password_hash": "", "mobile_account_updated_at": "", "mobile_password_version": "",
		}}); err != nil {
		return err
	}
	_, err := db.Collection("mobile_sessions").DeleteMany(ctx, bson.M{"student_id": student.ID})
	return err
}

func (db *Database) StudentProfilePhotoKey(ctx context.Context, studentID string) (string, error) {
	var student struct {
		PhotoKey string `bson:"profile_photo_key"`
	}
	err := db.Collection("students").FindOne(ctx, bson.M{"_id": studentID},
		options.FindOne().SetProjection(bson.M{"profile_photo_key": 1})).Decode(&student)
	if err != nil {
		return "", err
	}
	return student.PhotoKey, nil
}

func (db *Database) SetStudentProfilePhotoKey(ctx context.Context, studentID, key string) (string, error) {
	change := bson.M{"$set": bson.M{"profile_photo_key": key, "updated_at": time.Now().UTC()}}
	if key == "" {
		change = bson.M{"$unset": bson.M{"profile_photo_key": ""}, "$set": bson.M{"updated_at": time.Now().UTC()}}
	}
	var before struct {
		PhotoKey string `bson:"profile_photo_key"`
	}
	err := db.Collection("students").FindOneAndUpdate(ctx, bson.M{"_id": studentID}, change,
		options.FindOneAndUpdate().SetReturnDocument(options.Before).SetProjection(bson.M{"profile_photo_key": 1})).Decode(&before)
	if err != nil {
		return "", err
	}
	return before.PhotoKey, nil
}

func (db *Database) AuthenticateStudent(ctx context.Context, nim, password string) (StudentIdentity, error) {
	nim = strings.TrimSpace(nim)
	var doc struct {
		ID              string `bson:"_id"`
		NIM             string `bson:"nim"`
		Name            string `bson:"name"`
		ClassID         string `bson:"class_id"`
		PasswordHash    []byte `bson:"mobile_password_hash"`
		PasswordVersion string `bson:"mobile_password_version"`
	}
	err := db.Collection("students").FindOne(ctx, bson.M{"nim": nim}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return StudentIdentity{}, ErrInvalidCredentials
	}
	if err != nil {
		return StudentIdentity{}, err
	}
	if len(doc.PasswordHash) == 0 {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
		return StudentIdentity{}, ErrInvalidCredentials
	}
	if bcrypt.CompareHashAndPassword(doc.PasswordHash, []byte(password)) != nil {
		return StudentIdentity{}, ErrInvalidCredentials
	}
	return StudentIdentity{
		ID: doc.ID, NIM: doc.NIM, Name: doc.Name, ClassID: doc.ClassID,
		PasswordVersion: doc.PasswordVersion,
	}, nil
}

func (db *Database) CreateMobileSession(ctx context.Context, student StudentIdentity) (string, time.Time, error) {
	var current struct {
		PasswordHash    []byte `bson:"mobile_password_hash"`
		PasswordVersion string `bson:"mobile_password_version"`
	}
	if err := db.Collection("students").FindOne(ctx, bson.M{"_id": student.ID}).Decode(&current); err != nil {
		return "", time.Time{}, err
	}
	if len(current.PasswordHash) == 0 || current.PasswordVersion == "" || current.PasswordVersion != student.PasswordVersion {
		return "", time.Time{}, ErrInvalidCredentials
	}
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return "", time.Time{}, fmt.Errorf("generate mobile session token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes[:])
	expiresAt := time.Now().UTC().Add(MobileSessionLifetime)
	_, err := db.Collection("mobile_sessions").InsertOne(ctx, bson.M{
		"token_hash":       mobileTokenHash(token),
		"student_id":       student.ID,
		"password_version": current.PasswordVersion,
		"expires_at":       expiresAt,
		"created_at":       time.Now().UTC(),
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

func (db *Database) StudentByMobileToken(ctx context.Context, token string) (StudentIdentity, error) {
	var session struct {
		StudentID       string    `bson:"student_id"`
		PasswordVersion string    `bson:"password_version"`
		ExpiresAt       time.Time `bson:"expires_at"`
	}
	err := db.Collection("mobile_sessions").FindOne(ctx, bson.M{"token_hash": mobileTokenHash(token)}).Decode(&session)
	if err != nil {
		return StudentIdentity{}, err
	}
	if !session.ExpiresAt.After(time.Now()) {
		_, _ = db.Collection("mobile_sessions").DeleteOne(ctx, bson.M{"token_hash": mobileTokenHash(token)})
		return StudentIdentity{}, mongo.ErrNoDocuments
	}
	var doc struct {
		ID              string `bson:"_id"`
		NIM             string `bson:"nim"`
		Name            string `bson:"name"`
		ClassID         string `bson:"class_id"`
		PasswordHash    []byte `bson:"mobile_password_hash"`
		PasswordVersion string `bson:"mobile_password_version"`
	}
	if err := db.Collection("students").FindOne(ctx, bson.M{"_id": session.StudentID}).Decode(&doc); err != nil {
		return StudentIdentity{}, err
	}
	if len(doc.PasswordHash) == 0 || doc.PasswordVersion == "" || doc.PasswordVersion != session.PasswordVersion {
		return StudentIdentity{}, mongo.ErrNoDocuments
	}
	return StudentIdentity{
		ID: doc.ID, NIM: doc.NIM, Name: doc.Name, ClassID: doc.ClassID,
		PasswordVersion: doc.PasswordVersion,
	}, nil
}

func (db *Database) RevokeMobileSession(ctx context.Context, token string) error {
	if token == "" {
		return errors.New("mobile session token is required")
	}
	_, err := db.Collection("mobile_sessions").DeleteOne(ctx, bson.M{"token_hash": mobileTokenHash(token)})
	return err
}

func mobileTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
