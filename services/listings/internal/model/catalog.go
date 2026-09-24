package model

// Manufacturer is one vehicle make in the seeded vehicle catalog (e.g.
// "Toyota"). GroupName is the upstream dataset's grouping key, kept for
// provenance. HasModels tells whether this make ships a curated model list in
// THIS category (false for brand-only picker categories such as televisions).
type Manufacturer struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	GroupName string `json:"group_name"`
	HasModels bool   `json:"has_models"`
}

// VehicleModel is one model of a manufacturer within one marketplace category.
// CategoryID pins the model to its category because a manufacturer can span
// several (Apple makes phones AND laptops) — model lists always resolve per
// category. YearStart/YearEnd come from the catalog (nil when unknown).
type VehicleModel struct {
	ID             int64  `json:"id"`
	CategoryID     string `json:"category_id"`
	ManufacturerID int64  `json:"manufacturer_id"`
	Name           string `json:"name"`
	YearStart      *int   `json:"year_start"`
	YearEnd        *int   `json:"year_end"`
}

// VehicleEngine is one engine variant of a model. Column names mirror the
// category_attributes keys so the sell flow can copy a row straight into listing
// attributes; fuel/gearbox/drive_type hold normalized Croatian enum values (nil
// when unmappable). Label/Generation are display fields — the "line" is flattened
// onto the engine row instead of being a separate table.
type VehicleEngine struct {
	ID              int64    `json:"id"`
	ModelID         int64    `json:"model_id"`
	Label           string   `json:"label"`
	Generation      string   `json:"generation"`
	Fuel            *string  `json:"fuel"`
	Gearbox         *string  `json:"gearbox"`
	DriveType       *string  `json:"drive_type"`
	EngineSizeCm3   *int     `json:"engine_size_cm3"`
	PowerHp         *int     `json:"power_hp"`
	CylindersCount  *int     `json:"cylinders_count"`
	ConsumptionL100 *float64 `json:"consumption_l100"`
	TorqueNm        *int     `json:"torque_nm"`
}
