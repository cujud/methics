use std::{env, net::SocketAddr, sync::Arc};

use axum::{
    Json, Router,
    extract::{Path, Query, State},
    http::{HeaderMap, StatusCode},
    response::{IntoResponse, Response},
    routing::{delete, get, post},
};
use chrono::{Datelike, Duration, NaiveDate, NaiveTime, Timelike, Utc, Weekday};
use futures_util::TryStreamExt;
use mongodb::{
    Client, Collection, Database, IndexModel,
    bson::{Document, doc},
    options::IndexOptions,
};
use serde::{Deserialize, Serialize};
use subtle::ConstantTimeEq;

const COURSES: [(&str, &str, &str); 3] = [
    ("SC", "Sistem Cerdas", "sistem-cerdas"),
    ("SE", "Software Engineer", "software-engineer"),
    ("IOT", "Internet of Things", "internet-of-things"),
];

#[derive(Clone)]
struct AppState {
    db: Database,
    service_token: Arc<String>,
}

fn require_administrator(actor: &Actor) -> Result<(), ApiError> {
    if actor.role == "administrator" {
        Ok(())
    } else {
        Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Hanya administrator yang dapat menambahkan mata kuliah.",
        ))
    }
}

fn normalize_course_input(input: CourseInput) -> Result<Course, ApiError> {
    let code = input.code.trim().to_ascii_uppercase();
    let name = input.name.trim();
    let valid_code = !code.is_empty()
        && code.len() <= 20
        && code
            .chars()
            .next()
            .is_some_and(|character| character.is_ascii_alphanumeric())
        && code
            .chars()
            .all(|character| character.is_ascii_alphanumeric() || matches!(character, '_' | '-'));
    if !valid_code || name.is_empty() || name.chars().count() > 120 {
        return Err(ApiError::bad_request(
            "Kode harus 1-20 karakter (huruf, angka, _ atau -), dan nama 1-120 karakter.",
        ));
    }

    Ok(Course {
        id: format!("course-{}", code.to_ascii_lowercase()),
        code,
        name: name.to_owned(),
        active: true,
    })
}

#[derive(Debug)]
struct ApiError {
    status: StatusCode,
    code: &'static str,
    message: String,
}

impl ApiError {
    fn new(status: StatusCode, code: &'static str, message: impl Into<String>) -> Self {
        Self {
            status,
            code,
            message: message.into(),
        }
    }

    fn bad_request(message: impl Into<String>) -> Self {
        Self::new(StatusCode::BAD_REQUEST, "invalid_request", message)
    }

    fn internal() -> Self {
        Self::new(
            StatusCode::INTERNAL_SERVER_ERROR,
            "internal_error",
            "Layanan mata kuliah gagal memproses permintaan.",
        )
    }
}

impl IntoResponse for ApiError {
    fn into_response(self) -> Response {
        (
            self.status,
            Json(serde_json::json!({
                "error": { "code": self.code, "message": self.message }
            })),
        )
            .into_response()
    }
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct Actor {
    role: String,
    #[serde(default)]
    user_id: String,
    #[serde(default)]
    display_name: String,
    #[serde(default)]
    class_ids: Vec<String>,
    #[serde(default)]
    student_class_id: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct Course {
    id: String,
    code: String,
    name: String,
    active: bool,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct CourseInput {
    code: String,
    name: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct Schedule {
    id: String,
    course_id: String,
    course_code: String,
    name: String,
    class_id: String,
    room: String,
    lecturer: String,
    lecturer_id: String,
    day_of_week: i32,
    start_time: String,
    end_time: String,
    semester: String,
    #[serde(default)]
    device_id: String,
    active: bool,
    created_at: String,
    updated_at: String,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct ScheduleView {
    #[serde(flatten)]
    schedule: Schedule,
    changes: Vec<ScheduleChange>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ScheduleInput {
    course_code: String,
    class_id: String,
    room: String,
    #[serde(default)]
    lecturer: String,
    day_of_week: i32,
    start_time: String,
    end_time: String,
    semester: String,
    #[serde(default)]
    device_id: String,
    active: Option<bool>,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ScheduleChange {
    id: String,
    schedule_id: String,
    original_date: String,
    new_date: String,
    reason: String,
    changed_by: String,
    changed_by_name: String,
    created_at: String,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct RescheduleInput {
    original_date: String,
    new_date: String,
    reason: String,
}

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct Occurrence {
    #[serde(flatten)]
    schedule: Schedule,
    date: String,
    original_date: String,
    occurrence_day_of_week: i32,
    rescheduled: bool,
    reschedule_reason: Option<String>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ListQuery {
    #[serde(default)]
    class_id: String,
    #[serde(default)]
    semester: String,
    #[serde(default)]
    active: Option<bool>,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct OccurrenceQuery {
    class_id: String,
    semester: String,
    from: String,
    to: String,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ResolveQuery {
    device_id: String,
    semester: String,
    at: String,
    #[serde(default)]
    class_id: String,
}

#[derive(Debug, Deserialize)]
struct DateQuery {
    date: String,
}

fn collection<T: Send + Sync>(db: &Database, name: &str) -> Collection<T> {
    db.collection(name)
}

fn authorize(headers: &HeaderMap, token: &str) -> Result<Actor, ApiError> {
    let expected = format!("Bearer {token}");
    let provided = headers
        .get("authorization")
        .and_then(|value| value.to_str().ok())
        .unwrap_or("");
    if provided.len() != expected.len()
        || !bool::from(provided.as_bytes().ct_eq(expected.as_bytes()))
    {
        return Err(ApiError::new(
            StatusCode::UNAUTHORIZED,
            "unauthorized",
            "Autentikasi layanan diperlukan.",
        ));
    }
    let role = headers
        .get("x-actor-role")
        .and_then(|value| value.to_str().ok())
        .unwrap_or("");
    if role.is_empty() {
        return Err(ApiError::new(
            StatusCode::UNAUTHORIZED,
            "unauthorized",
            "Identitas pengguna tidak tersedia.",
        ));
    }
    let classes = headers
        .get("x-actor-class-ids")
        .and_then(|value| value.to_str().ok())
        .unwrap_or("")
        .split(',')
        .filter(|value| !value.is_empty())
        .map(str::to_owned)
        .collect();
    Ok(Actor {
        role: role.to_owned(),
        user_id: headers
            .get("x-actor-id")
            .and_then(|value| value.to_str().ok())
            .unwrap_or("")
            .to_owned(),
        display_name: headers
            .get("x-actor-name")
            .and_then(|value| value.to_str().ok())
            .unwrap_or("")
            .to_owned(),
        class_ids: classes,
        student_class_id: headers
            .get("x-student-class-id")
            .and_then(|value| value.to_str().ok())
            .unwrap_or("")
            .to_owned(),
    })
}

fn require_manager(actor: &Actor) -> Result<(), ApiError> {
    if actor.role == "administrator" || actor.role == "dosen" {
        Ok(())
    } else {
        Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Hanya administrator atau dosen yang dapat mengelola jadwal.",
        ))
    }
}

fn can_access_class(actor: &Actor, class_id: &str) -> bool {
    match actor.role.as_str() {
        "administrator" => true,
        "dosen" => actor
            .class_ids
            .iter()
            .any(|id| id.eq_ignore_ascii_case(class_id)),
        "student" => actor.student_class_id.eq_ignore_ascii_case(class_id),
        _ => false,
    }
}

async fn health() -> &'static str {
    "ok"
}

async fn courses(
    State(state): State<AppState>,
    headers: HeaderMap,
) -> Result<Json<Vec<Course>>, ApiError> {
    authorize(&headers, &state.service_token)?;
    let cursor = collection::<Course>(&state.db, "course_catalog")
        .find(doc! { "active": true })
        .sort(doc! { "name": 1 })
        .await
        .map_err(|_| ApiError::internal())?;
    let items = cursor
        .try_collect()
        .await
        .map_err(|_| ApiError::internal())?;
    Ok(Json(items))
}

async fn create_course(
    State(state): State<AppState>,
    headers: HeaderMap,
    Json(input): Json<CourseInput>,
) -> Result<(StatusCode, Json<Course>), ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    require_administrator(&actor)?;

    let course = normalize_course_input(input)?;
    let catalog = collection::<Course>(&state.db, "course_catalog");
    if catalog
        .find_one(doc! { "code": &course.code })
        .await
        .map_err(|_| ApiError::internal())?
        .is_some()
    {
        return Err(ApiError::new(
            StatusCode::CONFLICT,
            "course_code_exists",
            "Kode mata kuliah sudah digunakan.",
        ));
    }

    if catalog.insert_one(&course).await.is_err() {
        if catalog
            .find_one(doc! { "code": &course.code })
            .await
            .map_err(|_| ApiError::internal())?
            .is_some()
        {
            return Err(ApiError::new(
                StatusCode::CONFLICT,
                "course_code_exists",
                "Kode mata kuliah sudah digunakan.",
            ));
        }
        return Err(ApiError::internal());
    }
    Ok((StatusCode::CREATED, Json(course)))
}

async fn delete_course(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Result<Json<serde_json::Value>, ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    require_administrator(&actor)?;

    let catalog = collection::<Course>(&state.db, "course_catalog");
    let course = catalog
        .find_one(doc! { "id": &id, "active": true })
        .await
        .map_err(|_| ApiError::internal())?
        .ok_or_else(|| {
            ApiError::new(
                StatusCode::NOT_FOUND,
                "course_not_found",
                "Mata kuliah tidak ditemukan.",
            )
        })?;

    let schedule_count = collection::<Schedule>(&state.db, "course_schedules")
        .count_documents(doc! {
            "$or": [
                { "courseId": &course.id },
                { "courseCode": &course.code },
            ]
        })
        .await
        .map_err(|_| ApiError::internal())?;
    if schedule_count > 0 {
        return Err(ApiError::new(
            StatusCode::CONFLICT,
            "course_in_use",
            "Mata kuliah tidak dapat dihapus karena sudah digunakan pada jadwal.",
        ));
    }

    let result = catalog
        .delete_one(doc! { "id": &course.id, "active": true })
        .await
        .map_err(|_| ApiError::internal())?;
    if result.deleted_count == 0 {
        return Err(ApiError::new(
            StatusCode::NOT_FOUND,
            "course_not_found",
            "Mata kuliah tidak ditemukan.",
        ));
    }
    Ok(Json(
        serde_json::json!({ "id": course.id, "deleted": true }),
    ))
}

async fn list_schedules(
    State(state): State<AppState>,
    headers: HeaderMap,
    Query(query): Query<ListQuery>,
) -> Result<Json<serde_json::Value>, ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    let mut filter = doc! {};
    if !query.class_id.is_empty() {
        if !can_access_class(&actor, &query.class_id) {
            return Err(ApiError::new(
                StatusCode::FORBIDDEN,
                "forbidden",
                "Anda tidak memiliki akses ke kelas ini.",
            ));
        }
        filter.insert("classId", query.class_id);
    } else if actor.role == "dosen" {
        filter.insert("classId", doc! { "$in": actor.class_ids.clone() });
    } else if actor.role == "student" {
        filter.insert("classId", actor.student_class_id.clone());
    }
    if !query.semester.is_empty() {
        filter.insert("semester", query.semester);
    }
    filter.insert("active", query.active.unwrap_or(true));
    let cursor = collection::<Schedule>(&state.db, "course_schedules")
        .find(filter)
        .sort(doc! { "dayOfWeek": 1, "startTime": 1 })
        .await
        .map_err(|_| ApiError::internal())?;
    let schedules: Vec<Schedule> = cursor
        .try_collect()
        .await
        .map_err(|_| ApiError::internal())?;
    let mut views = Vec::with_capacity(schedules.len());
    for schedule in schedules {
        views.push(ScheduleView {
            changes: get_changes(&state.db, &schedule.id).await?,
            schedule,
        });
    }
    Ok(Json(serde_json::json!({ "schedules": views })))
}

async fn get_schedule_handler(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Result<Json<Schedule>, ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    let schedule = get_schedule(&state.db, &id).await?;
    if !can_access_class(&actor, &schedule.class_id) {
        return Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Anda tidak memiliki akses ke kelas ini.",
        ));
    }
    Ok(Json(schedule))
}

async fn create_schedule(
    State(state): State<AppState>,
    headers: HeaderMap,
    Json(input): Json<ScheduleInput>,
) -> Result<(StatusCode, Json<Schedule>), ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    require_manager(&actor)?;
    let schedule = normalize_schedule(&state.db, input, &actor, None).await?;
    if !can_access_class(&actor, &schedule.class_id) {
        return Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Anda tidak memiliki izin mengelola jadwal kelas ini.",
        ));
    }
    validate_class_and_device(&state.db, &schedule.class_id, &schedule.device_id).await?;
    ensure_no_weekly_conflict(&state.db, &schedule, None).await?;
    collection::<Schedule>(&state.db, "course_schedules")
        .insert_one(&schedule)
        .await
        .map_err(|_| ApiError::internal())?;
    Ok((StatusCode::CREATED, Json(schedule)))
}

async fn update_schedule(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    Json(input): Json<ScheduleInput>,
) -> Result<Json<Schedule>, ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    require_manager(&actor)?;
    let old = get_schedule(&state.db, &id).await?;
    if !can_access_class(&actor, &old.class_id) {
        return Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Anda tidak memiliki izin mengelola jadwal ini.",
        ));
    }
    let mut schedule = normalize_schedule(&state.db, input, &actor, Some(&old)).await?;
    schedule.id = id.clone();
    schedule.created_at = old.created_at;
    schedule.updated_at = Utc::now().to_rfc3339();
    validate_class_and_device(&state.db, &schedule.class_id, &schedule.device_id).await?;
    ensure_no_weekly_conflict(&state.db, &schedule, Some(&id)).await?;
    collection::<Schedule>(&state.db, "course_schedules")
        .replace_one(doc! { "id": &id }, &schedule)
        .await
        .map_err(|_| ApiError::internal())?;
    Ok(Json(schedule))
}

async fn delete_schedule(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Result<Json<serde_json::Value>, ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    require_manager(&actor)?;
    let schedule = get_schedule(&state.db, &id).await?;
    if !can_access_class(&actor, &schedule.class_id) {
        return Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Anda tidak memiliki izin mengelola jadwal ini.",
        ));
    }
    collection::<Schedule>(&state.db, "course_schedules")
        .update_one(
            doc! { "id": &id },
            doc! { "$set": { "active": false, "updatedAt": Utc::now().to_rfc3339() } },
        )
        .await
        .map_err(|_| ApiError::internal())?;
    Ok(Json(serde_json::json!({ "id": id, "deleted": true })))
}

async fn reschedule(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    Json(input): Json<RescheduleInput>,
) -> Result<(StatusCode, Json<ScheduleChange>), ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    require_manager(&actor)?;
    let schedule = get_schedule(&state.db, &id).await?;
    if !can_access_class(&actor, &schedule.class_id) {
        return Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Anda tidak memiliki izin mengubah jadwal ini.",
        ));
    }
    if !schedule.active {
        return Err(ApiError::new(
            StatusCode::CONFLICT,
            "schedule_inactive",
            "Jadwal tidak aktif.",
        ));
    }
    let original = parse_date(&input.original_date)?;
    let next = parse_date(&input.new_date)?;
    if next <= original || input.reason.trim().is_empty() || input.reason.trim().len() > 300 {
        return Err(ApiError::bad_request(
            "Tanggal pengganti harus setelah tanggal semula dan alasan wajib diisi (maksimal 300 karakter).",
        ));
    }
    if weekday_number(original) != schedule.day_of_week {
        return Err(ApiError::bad_request(
            "Tanggal semula bukan hari jadwal mata kuliah ini.",
        ));
    }
    let changes = collection::<ScheduleChange>(&state.db, "course_schedule_changes");
    if changes
        .find_one(doc! { "scheduleId": &id, "originalDate": &input.original_date })
        .await
        .map_err(|_| ApiError::internal())?
        .is_some()
    {
        return Err(ApiError::new(
            StatusCode::CONFLICT,
            "occurrence_changed",
            "Pertemuan ini sudah pernah diubah.",
        ));
    }
    ensure_no_occurrence_conflict(&state.db, &schedule, &input.new_date).await?;
    let change = ScheduleChange {
        id: format!("{id}:{}", input.original_date),
        schedule_id: id,
        original_date: input.original_date,
        new_date: input.new_date,
        reason: input.reason.trim().to_owned(),
        changed_by: actor.user_id,
        changed_by_name: actor.display_name,
        created_at: Utc::now().to_rfc3339(),
    };
    changes.insert_one(&change).await.map_err(|_| {
        ApiError::new(
            StatusCode::CONFLICT,
            "occurrence_changed",
            "Pertemuan ini sudah pernah diubah.",
        )
    })?;
    Ok((StatusCode::CREATED, Json(change)))
}

async fn occurrences(
    State(state): State<AppState>,
    headers: HeaderMap,
    Query(query): Query<OccurrenceQuery>,
) -> Result<Json<Vec<Occurrence>>, ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    if !can_access_class(&actor, &query.class_id) {
        return Err(ApiError::new(
            StatusCode::FORBIDDEN,
            "forbidden",
            "Anda tidak memiliki akses ke kelas ini.",
        ));
    }
    let from = parse_date(&query.from)?;
    let to = parse_date(&query.to)?;
    let days = (to - from).num_days();
    if days < 0 || days > 62 {
        return Err(ApiError::bad_request("Rentang jadwal maksimal 63 hari."));
    }
    let schedules = list_active_for_class(&state.db, &query.class_id, &query.semester).await?;
    let mut result = Vec::new();
    for schedule in schedules {
        let changes = get_changes(&state.db, &schedule.id).await?;
        result.extend(occurrences_for_schedule(&schedule, &changes, from, to));
    }
    result.sort_by(|a, b| {
        a.date
            .cmp(&b.date)
            .then(a.schedule.start_time.cmp(&b.schedule.start_time))
    });
    Ok(Json(result))
}

async fn occurrence(
    State(state): State<AppState>,
    headers: HeaderMap,
    Path(id): Path<String>,
    Query(query): Query<DateQuery>,
) -> Result<Json<Occurrence>, ApiError> {
    let actor = authorize(&headers, &state.service_token)?;
    let schedule = get_schedule(&state.db, &id).await?;
    if !can_access_class(&actor, &schedule.class_id) || !schedule.active {
        return Err(ApiError::new(
            StatusCode::NOT_FOUND,
            "schedule_not_found",
            "Jadwal tidak ditemukan.",
        ));
    }
    let date = parse_date(&query.date)?;
    let changes = get_changes(&state.db, &id).await?;
    occurrences_for_schedule(&schedule, &changes, date, date)
        .into_iter()
        .next()
        .map(Json)
        .ok_or_else(|| {
            ApiError::new(
                StatusCode::NOT_FOUND,
                "occurrence_not_found",
                "Tidak ada pertemuan pada tanggal tersebut.",
            )
        })
}

async fn resolve(
    State(state): State<AppState>,
    headers: HeaderMap,
    Query(query): Query<ResolveQuery>,
) -> Result<Json<Option<Occurrence>>, ApiError> {
    authorize(&headers, &state.service_token)?;
    let at = chrono::DateTime::parse_from_rfc3339(&query.at)
        .map_err(|_| ApiError::bad_request("Waktu pemindaian tidak valid."))?
        .with_timezone(&chrono::FixedOffset::east_opt(8 * 3600).expect("valid WITA offset"));
    let date = at.date_naive();
    let at_time = at.time();
    let cursor = collection::<Schedule>(&state.db, "course_schedules")
        .find(doc! { "deviceId": &query.device_id, "semester": &query.semester, "active": true })
        .await
        .map_err(|_| ApiError::internal())?;
    let schedules: Vec<Schedule> = cursor
        .try_collect()
        .await
        .map_err(|_| ApiError::internal())?;
    let mut matches = Vec::new();
    for schedule in schedules {
        if !query.class_id.is_empty() && !schedule.class_id.eq_ignore_ascii_case(&query.class_id) {
            continue;
        }
        let changes = get_changes(&state.db, &schedule.id).await?;
        for item in occurrences_for_schedule(&schedule, &changes, date, date) {
            let start = NaiveTime::parse_from_str(&item.schedule.start_time, "%H:%M")
                .map_err(|_| ApiError::internal())?;
            let end = NaiveTime::parse_from_str(&item.schedule.end_time, "%H:%M")
                .map_err(|_| ApiError::internal())?;
            let current_minutes = (at_time.hour() as i32) * 60 + at_time.minute() as i32;
            let start_minutes = (start.hour() as i32) * 60 + start.minute() as i32;
            let end_minutes = (end.hour() as i32) * 60 + end.minute() as i32;
            if current_minutes >= start_minutes - 10 && current_minutes <= end_minutes + 15 {
                matches.push(item);
            }
        }
    }
    if matches.len() > 1 {
        return Ok(Json(None));
    }
    Ok(Json(matches.into_iter().next()))
}

async fn normalize_schedule(
    db: &Database,
    input: ScheduleInput,
    actor: &Actor,
    existing: Option<&Schedule>,
) -> Result<Schedule, ApiError> {
    let course_code = input.course_code.trim().to_uppercase();
    let course = collection::<Course>(db, "course_catalog")
        .find_one(doc! { "code": &course_code, "active": true })
        .await
        .map_err(|_| ApiError::internal())?
        .ok_or_else(|| ApiError::bad_request("Pilih salah satu mata kuliah yang tersedia."))?;
    let class_id = input.class_id.trim().to_uppercase();
    let room = input.room.trim();
    let semester = input.semester.trim();
    let lecturer = if actor.role == "dosen" {
        actor.display_name.trim()
    } else {
        input.lecturer.trim()
    };
    let start = NaiveTime::parse_from_str(input.start_time.trim(), "%H:%M");
    let end = NaiveTime::parse_from_str(input.end_time.trim(), "%H:%M");
    if class_id.is_empty()
        || room.is_empty()
        || room.len() > 120
        || lecturer.is_empty()
        || lecturer.len() > 120
        || semester.is_empty()
        || semester.len() > 40
        || !(1..=7).contains(&input.day_of_week)
        || start.is_err()
        || end.is_err()
        || start.unwrap() >= end.unwrap()
    {
        return Err(ApiError::bad_request(
            "Periksa kelas, ruang, dosen, semester, hari, dan waktu kuliah.",
        ));
    }
    let old = existing;
    Ok(Schedule {
        id: old
            .map(|item| item.id.clone())
            .unwrap_or_else(|| format!("course-{}", uuid::Uuid::new_v4())),
        course_id: course.id,
        course_code,
        name: course.name,
        class_id,
        room: room.to_owned(),
        lecturer: lecturer.to_owned(),
        lecturer_id: if actor.role == "dosen" {
            actor.user_id.clone()
        } else {
            old.map(|item| item.lecturer_id.clone()).unwrap_or_default()
        },
        day_of_week: input.day_of_week,
        start_time: start.unwrap().format("%H:%M").to_string(),
        end_time: end.unwrap().format("%H:%M").to_string(),
        semester: semester.to_owned(),
        device_id: input.device_id.trim().to_owned(),
        active: input
            .active
            .unwrap_or_else(|| old.map(|item| item.active).unwrap_or(true)),
        created_at: old
            .map(|item| item.created_at.clone())
            .unwrap_or_else(|| Utc::now().to_rfc3339()),
        updated_at: Utc::now().to_rfc3339(),
    })
}

async fn validate_class_and_device(
    db: &Database,
    class_id: &str,
    device_id: &str,
) -> Result<(), ApiError> {
    if collection::<Document>(db, "classes")
        .find_one(doc! { "_id": class_id })
        .await
        .map_err(|_| ApiError::internal())?
        .is_none()
    {
        return Err(ApiError::bad_request("Kelas tidak ditemukan."));
    }
    if !device_id.is_empty()
        && collection::<Document>(db, "devices")
            .find_one(doc! { "_id": device_id })
            .await
            .map_err(|_| ApiError::internal())?
            .is_none()
    {
        return Err(ApiError::bad_request("Perangkat QR tidak ditemukan."));
    }
    Ok(())
}

async fn ensure_no_weekly_conflict(
    db: &Database,
    schedule: &Schedule,
    exclude: Option<&str>,
) -> Result<(), ApiError> {
    let mut filter = doc! {
        "classId": &schedule.class_id, "semester": &schedule.semester,
        "dayOfWeek": schedule.day_of_week, "active": true,
    };
    if let Some(id) = exclude {
        filter.insert("id", doc! { "$ne": id });
    }
    let cursor = collection::<Schedule>(db, "course_schedules")
        .find(filter)
        .await
        .map_err(|_| ApiError::internal())?;
    let existing: Vec<Schedule> = cursor
        .try_collect()
        .await
        .map_err(|_| ApiError::internal())?;
    for item in existing {
        if overlaps(
            &schedule.start_time,
            &schedule.end_time,
            &item.start_time,
            &item.end_time,
        ) {
            return Err(ApiError::new(
                StatusCode::CONFLICT,
                "schedule_conflict",
                "Jadwal bertabrakan dengan mata kuliah lain di kelas ini.",
            ));
        }
    }
    Ok(())
}

async fn ensure_no_occurrence_conflict(
    db: &Database,
    schedule: &Schedule,
    date: &str,
) -> Result<(), ApiError> {
    let target = parse_date(date)?;
    let schedules = list_active_for_class(db, &schedule.class_id, &schedule.semester).await?;
    for item in schedules {
        let changes = get_changes(db, &item.id).await?;
        if !occurrences_for_schedule(&item, &changes, target, target).is_empty() {
            if overlaps(
                &schedule.start_time,
                &schedule.end_time,
                &item.start_time,
                &item.end_time,
            ) {
                return Err(ApiError::new(
                    StatusCode::CONFLICT,
                    "schedule_conflict",
                    "Waktu pengganti bertabrakan dengan jadwal lain di kelas ini.",
                ));
            }
        }
    }
    Ok(())
}

fn overlaps(start_a: &str, end_a: &str, start_b: &str, end_b: &str) -> bool {
    start_a < end_b && start_b < end_a
}

async fn get_schedule(db: &Database, id: &str) -> Result<Schedule, ApiError> {
    collection::<Schedule>(db, "course_schedules")
        .find_one(doc! { "id": id })
        .await
        .map_err(|_| ApiError::internal())?
        .ok_or_else(|| {
            ApiError::new(
                StatusCode::NOT_FOUND,
                "schedule_not_found",
                "Jadwal tidak ditemukan.",
            )
        })
}

async fn list_active_for_class(
    db: &Database,
    class_id: &str,
    semester: &str,
) -> Result<Vec<Schedule>, ApiError> {
    let cursor = collection::<Schedule>(db, "course_schedules")
        .find(doc! { "classId": class_id, "semester": semester, "active": true })
        .await
        .map_err(|_| ApiError::internal())?;
    cursor.try_collect().await.map_err(|_| ApiError::internal())
}

async fn get_changes(db: &Database, schedule_id: &str) -> Result<Vec<ScheduleChange>, ApiError> {
    let cursor = collection::<ScheduleChange>(db, "course_schedule_changes")
        .find(doc! { "scheduleId": schedule_id })
        .await
        .map_err(|_| ApiError::internal())?;
    cursor.try_collect().await.map_err(|_| ApiError::internal())
}

fn occurrences_for_schedule(
    schedule: &Schedule,
    changes: &[ScheduleChange],
    from: NaiveDate,
    to: NaiveDate,
) -> Vec<Occurrence> {
    let overridden: std::collections::HashSet<&str> = changes
        .iter()
        .map(|change| change.original_date.as_str())
        .collect();
    let mut result = Vec::new();
    let mut date = from;
    while date <= to {
        let key = date.format("%Y-%m-%d").to_string();
        if weekday_number(date) == schedule.day_of_week && !overridden.contains(key.as_str()) {
            result.push(make_occurrence(schedule, &key, &key, false, None));
        }
        date += Duration::days(1);
    }
    for change in changes {
        if let Ok(new_date) = parse_date(&change.new_date) {
            if new_date >= from && new_date <= to {
                result.push(make_occurrence(
                    schedule,
                    &change.new_date,
                    &change.original_date,
                    true,
                    Some(change.reason.clone()),
                ));
            }
        }
    }
    result
}

fn make_occurrence(
    schedule: &Schedule,
    date: &str,
    original_date: &str,
    rescheduled: bool,
    reason: Option<String>,
) -> Occurrence {
    let mut instance = schedule.clone();
    let occurrence_date = parse_date(date).expect("validated occurrence date");
    instance.day_of_week = weekday_number(occurrence_date);
    Occurrence {
        schedule: instance,
        date: date.to_owned(),
        original_date: original_date.to_owned(),
        occurrence_day_of_week: weekday_number(occurrence_date),
        rescheduled,
        reschedule_reason: reason,
    }
}

fn parse_date(value: &str) -> Result<NaiveDate, ApiError> {
    NaiveDate::parse_from_str(value, "%Y-%m-%d")
        .map_err(|_| ApiError::bad_request("Tanggal harus berformat YYYY-MM-DD."))
}

fn weekday_number(date: NaiveDate) -> i32 {
    match date.weekday() {
        Weekday::Mon => 1,
        Weekday::Tue => 2,
        Weekday::Wed => 3,
        Weekday::Thu => 4,
        Weekday::Fri => 5,
        Weekday::Sat => 6,
        Weekday::Sun => 7,
    }
}

async fn seed_and_migrate(db: &Database) -> Result<(), Box<dyn std::error::Error>> {
    for (code, name, id) in COURSES {
        collection::<Course>(db, "course_catalog")
            .update_one(
                doc! { "id": id },
                doc! { "$setOnInsert": { "id": id, "code": code, "name": name, "active": true } },
            )
            .upsert(true)
            .await?;
    }
    collection::<Schedule>(db, "course_schedules")
        .create_index(
            IndexModel::builder()
                .keys(doc! { "id": 1 })
                .options(IndexOptions::builder().unique(true).build())
                .build(),
        )
        .await?;
    collection::<Course>(db, "course_catalog")
        .create_index(
            IndexModel::builder()
                .keys(doc! { "id": 1 })
                .options(IndexOptions::builder().unique(true).build())
                .build(),
        )
        .await?;
    collection::<Course>(db, "course_catalog")
        .create_index(
            IndexModel::builder()
                .keys(doc! { "code": 1 })
                .options(IndexOptions::builder().unique(true).build())
                .build(),
        )
        .await?;
    collection::<Schedule>(db, "course_schedules")
        .create_index(
            IndexModel::builder()
                .keys(doc! { "classId": 1, "semester": 1, "dayOfWeek": 1, "startTime": 1 })
                .build(),
        )
        .await?;
    collection::<ScheduleChange>(db, "course_schedule_changes")
        .create_index(
            IndexModel::builder()
                .keys(doc! { "scheduleId": 1, "originalDate": 1 })
                .options(IndexOptions::builder().unique(true).build())
                .build(),
        )
        .await?;
    migrate_legacy_schedules(db).await?;
    Ok(())
}

async fn migrate_legacy_schedules(db: &Database) -> Result<(), Box<dyn std::error::Error>> {
    let mut cursor = collection::<Document>(db, "schedules")
        .find(doc! {})
        .await?;
    while let Some(old) = cursor.try_next().await? {
        let id = old.get_str("_id").unwrap_or_default();
        if id.is_empty()
            || collection::<Schedule>(db, "course_schedules")
                .find_one(doc! { "id": id })
                .await?
                .is_some()
        {
            continue;
        }
        let code = old.get_str("course_code").unwrap_or("SC").to_uppercase();
        let name = old.get_str("name").unwrap_or("Sistem Cerdas").to_owned();
        let (course_id, course_code, course_name) = COURSES
            .iter()
            .find(|(known, _, _)| *known == code)
            .map(|(known_code, known_name, known_id)| {
                (
                    (*known_id).to_owned(),
                    (*known_code).to_owned(),
                    (*known_name).to_owned(),
                )
            })
            .unwrap_or_else(|| (format!("legacy-{code}"), code, name));
        let legacy = Schedule {
            id: id.to_owned(),
            course_id,
            course_code,
            name: course_name,
            class_id: old.get_str("class_id").unwrap_or_default().to_owned(),
            room: old.get_str("room").unwrap_or_default().to_owned(),
            lecturer: old.get_str("lecturer").unwrap_or_default().to_owned(),
            lecturer_id: String::new(),
            day_of_week: old.get_i32("day_of_week").unwrap_or(1),
            start_time: old.get_str("start_time").unwrap_or("07:30").to_owned(),
            end_time: old.get_str("end_time").unwrap_or("09:00").to_owned(),
            semester: old.get_str("semester").unwrap_or_default().to_owned(),
            device_id: old.get_str("device_id").unwrap_or_default().to_owned(),
            active: old.get_bool("active").unwrap_or(true),
            created_at: Utc::now().to_rfc3339(),
            updated_at: Utc::now().to_rfc3339(),
        };
        collection::<Schedule>(db, "course_schedules")
            .insert_one(legacy)
            .await?;
    }
    Ok(())
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    match dotenvy::dotenv() {
        Ok(_) => {}
        Err(error) if error.not_found() => {}
        Err(error) => return Err(error.into()),
    }
    let token =
        env::var("COURSE_SERVICE_TOKEN").map_err(|_| "COURSE_SERVICE_TOKEN wajib diatur")?;
    if token.len() < 32 {
        return Err("COURSE_SERVICE_TOKEN harus minimal 32 karakter".into());
    }
    let uri = env::var("MONGODB_URI").map_err(|_| "MONGODB_URI wajib diatur")?;
    let database_name = env::var("MONGODB_DATABASE").unwrap_or_else(|_| "attendance".to_owned());
    let address: SocketAddr = env::var("COURSE_SERVICE_ADDR")
        .unwrap_or_else(|_| "127.0.0.1:8091".to_owned())
        .parse()?;

    let client = Client::with_uri_str(uri).await?;
    let db = client.database(&database_name);
    db.run_command(doc! { "ping": 1 }).await?;
    seed_and_migrate(&db).await?;

    let state = AppState {
        db,
        service_token: Arc::new(token),
    };
    let app = Router::new()
        .route("/healthz", get(health))
        .route("/v1/courses", get(courses).post(create_course))
        .route("/v1/courses/{id}", delete(delete_course))
        .route("/v1/schedules", get(list_schedules).post(create_schedule))
        .route(
            "/v1/schedules/{id}",
            get(get_schedule_handler)
                .put(update_schedule)
                .delete(delete_schedule),
        )
        .route("/v1/schedules/{id}/reschedule", post(reschedule))
        .route("/v1/schedules/{id}/occurrence", get(occurrence))
        .route("/v1/occurrences", get(occurrences))
        .route("/v1/resolve", get(resolve))
        .with_state(state);
    let listener = tokio::net::TcpListener::bind(address).await?;
    println!("Methics course service listening on {address}");
    axum::serve(listener, app).await?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn normalize_course_input_uppercases_code_and_trims_name() {
        let course = normalize_course_input(CourseInput {
            code: " if204 ".to_owned(),
            name: "  Basis Data  ".to_owned(),
        })
        .expect("course input should be valid");

        assert_eq!(course.code, "IF204");
        assert_eq!(course.name, "Basis Data");
        assert_eq!(course.id, "course-if204");
        assert!(course.active);
    }

    #[test]
    fn normalize_course_input_rejects_invalid_code_and_empty_name() {
        for input in [
            CourseInput {
                code: "IF 204".to_owned(),
                name: "Basis Data".to_owned(),
            },
            CourseInput {
                code: "IF204".to_owned(),
                name: "   ".to_owned(),
            },
        ] {
            assert!(normalize_course_input(input).is_err());
        }
    }

    #[test]
    fn only_administrators_can_add_courses() {
        assert!(
            require_administrator(&Actor {
                role: "administrator".to_owned(),
                user_id: String::new(),
                display_name: String::new(),
                class_ids: Vec::new(),
                student_class_id: String::new(),
            })
            .is_ok()
        );

        assert_eq!(
            require_administrator(&Actor {
                role: "dosen".to_owned(),
                user_id: String::new(),
                display_name: String::new(),
                class_ids: Vec::new(),
                student_class_id: String::new(),
            })
            .expect_err("lecturers must not add courses")
            .status,
            StatusCode::FORBIDDEN
        );
    }
}
