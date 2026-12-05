package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Database membungkus koneksi MongoDB dan database aplikasi (MONGODB_DATABASE).
type Database struct {
	Client *mongo.Client
	DB     *mongo.Database
}

// Open membuka koneksi ke MongoDB, memastikan koneksi hidup dalam 8 detik,
// lalu menjalankan migrate (index) dan seed. Keduanya idempoten dan berjalan
// di setiap startup.
func Open(uri, dbName string) (*Database, error) {
	if uri == "" {
		uri = "mongodb://10.100.1.11:27017"
	}
	if dbName == "" {
		dbName = "attendance"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	clientOptions := options.Client().ApplyURI(uri)
	client, err := mongo.Connect(ctx, clientOptions)
	if err != nil {
		return nil, fmt.Errorf("connect to mongodb: %w", err)
	}

	if err = client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("ping mongodb: %w", err)
	}

	db := client.Database(dbName)
	store := &Database{
		Client: client,
		DB:     db,
	}

	if err = store.migrate(context.Background()); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("migrate mongodb indexes: %w", err)
	}

	if err = store.seed(context.Background()); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("seed mongodb: %w", err)
	}

	return store, nil
}

func (db *Database) Collection(name string) *mongo.Collection {
	return db.DB.Collection(name)
}

func (db *Database) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return db.Client.Disconnect(ctx)
}

func (db *Database) migrate(ctx context.Context) error {
	// Index untuk users: username unique
	_, err := db.Collection("users").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "username", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		return fmt.Errorf("index users.username: %w", err)
	}

	// Index untuk users: photo_key (otorisasi foto profil di /api/v1/images)
	_, err = db.Collection("users").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "photo_key", Value: 1}},
		Options: options.Index().SetSparse(true),
	})
	if err != nil {
		return fmt.Errorf("index users.photo_key: %w", err)
	}

	// Index untuk students: nim unique
	_, err = db.Collection("students").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "nim", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		return fmt.Errorf("index students.nim: %w", err)
	}

	// Index untuk students: class_id
	_, err = db.Collection("students").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "class_id", Value: 1}},
	})
	if err != nil {
		return fmt.Errorf("index students.class_id: %w", err)
	}

	// Index untuk class_students: compound unique
	_, err = db.Collection("class_students").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "class_id", Value: 1}, {Key: "student_id", Value: 1}},
		Options: options.Index().SetUnique(true),
	})
	if err != nil {
		return fmt.Errorf("index class_students: %w", err)
	}

	// Index untuk scan_events
	_, err = db.Collection("scan_events").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "scanned_at", Value: -1}}},
		{Keys: bson.D{{Key: "class_id", Value: 1}, {Key: "scanned_at", Value: -1}}},
		{Keys: bson.D{{Key: "student_id", Value: 1}, {Key: "scanned_at", Value: -1}}},
		{Keys: bson.D{{Key: "status", Value: 1}}},
		// image_key: pengecekan hak akses foto (GET /api/v1/images/...).
		{Keys: bson.D{{Key: "image_key", Value: 1}}, Options: options.Index().SetSparse(true)},
	})
	if err != nil {
		return fmt.Errorf("index scan_events: %w", err)
	}

	// Face enrollment images are audit artifacts only; enrollment state and
	// biometric templates are owned by methics-face.
	_, err = db.Collection("face_images").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "student_id", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "image_key", Value: 1}}, Options: options.Index().SetSparse(true)},
		{Keys: bson.D{{Key: "image_keys", Value: 1}}, Options: options.Index().SetSparse(true)},
	})
	if err != nil {
		return fmt.Errorf("index face_images: %w", err)
	}

	_, err = db.Collection("mobile_sessions").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "token_hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "expires_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
		{Keys: bson.D{{Key: "student_id", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("index mobile_sessions: %w", err)
	}

	_, err = db.Collection("schedules").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "class_id", Value: 1}, {Key: "semester", Value: 1}, {Key: "day_of_week", Value: 1}, {Key: "start_time", Value: 1}}},
		{Keys: bson.D{{Key: "device_id", Value: 1}}, Options: options.Index().SetSparse(true)},
	})
	if err != nil {
		return fmt.Errorf("index schedules: %w", err)
	}

	_, err = db.Collection("scan_events").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "student_id", Value: 1}, {Key: "schedule_id", Value: 1}, {Key: "scanned_at", Value: -1}},
	})
	if err != nil {
		return fmt.Errorf("index scan_events student schedule: %w", err)
	}
	_, err = db.Collection("scan_events").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "attendance_key", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)},
		{Keys: bson.D{{Key: "pending_expires_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
		{Keys: bson.D{{Key: "student_id", Value: 1}, {Key: "schedule_id", Value: 1}, {Key: "attendance_date", Value: 1}, {Key: "status", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("index scan_events async attendance: %w", err)
	}

	return nil
}

// seed meng-upsert data dasar (3 kelas dan 3 perangkat) dengan $setOnInsert:
// dokumen yang sudah ada tidak ditimpa. Kelas yang dihapus ditandai agar tidak
// dibuat kembali pada startup berikutnya.
// Mahasiswa TIDAK di-seed; semuanya didaftarkan manual lewat dashboard atau
// POST /api/v1/students, jadi mahasiswa yang dihapus tidak muncul kembali.
func (db *Database) seed(ctx context.Context) error {
	classes := []struct{ ID, Name string }{
		{"IK24-A", "Ilmu Komputer A"},
		{"IK24-B", "Ilmu Komputer B"},
		{"IK24-C", "Ilmu Komputer C"},
	}
	for _, class := range classes {
		err := db.Collection("deleted_classes").FindOne(ctx, bson.M{"_id": class.ID}).Err()
		if err == nil {
			continue
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return fmt.Errorf("check deleted class %s: %w", class.ID, err)
		}
		_, err = db.Collection("classes").UpdateOne(ctx,
			bson.M{"_id": class.ID},
			bson.M{"$setOnInsert": bson.M{"_id": class.ID, "name": class.Name}},
			options.Update().SetUpsert(true),
		)
		if err != nil {
			return fmt.Errorf("seed class %s: %w", class.ID, err)
		}
	}

	devices := []struct{ ID, Name string }{
		{"ESP32-GED-A1", "ESP32 Gedung A"},
		{"ESP32-GED-B1", "ESP32 Gedung B"},
		{"ESP32-QR-A1", "Layar QR Gedung A"},
	}
	for _, device := range devices {
		_, err := db.Collection("devices").UpdateOne(ctx,
			bson.M{"_id": device.ID},
			bson.M{"$setOnInsert": bson.M{"_id": device.ID, "name": device.Name}},
			options.Update().SetUpsert(true),
		)
		if err != nil {
			return fmt.Errorf("seed device %s: %w", device.ID, err)
		}
	}

	return nil
}
