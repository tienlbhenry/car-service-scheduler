package http

import (
	"time"

	"car-service-scheduler/internal/domain"
)

type createAppointmentRequest struct {
	WorkshopID    string `json:"workshop_id"`
	VehicleID     string `json:"vehicle_id"`
	ServiceTypeID string `json:"service_type_id"`
	StartTime     string `json:"start_time"`
}

type appointmentDetailResponse struct {
	ID          string                     `json:"id"`
	Status      string                     `json:"status"`
	StartTime   string                     `json:"start_time"`
	EndTime     string                     `json:"end_time"`
	Workshop    workshopSummaryResponse    `json:"workshop"`
	Customer    customerSummaryResponse    `json:"customer"`
	Vehicle     vehicleSummaryResponse     `json:"vehicle"`
	ServiceType serviceTypeSummaryResponse `json:"service_type"`
	ServiceBay  serviceBaySummaryResponse  `json:"service_bay"`
	Technician  technicianSummaryResponse  `json:"technician"`
	CreatedAt   string                     `json:"created_at"`
}

type workshopSummaryResponse struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Timezone  string `json:"timezone"`
	OpenTime  string `json:"open_time"`
	CloseTime string `json:"close_time"`
}

type customerSummaryResponse struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
}

type vehicleSummaryResponse struct {
	ID    string `json:"id"`
	VIN   string `json:"vin"`
	Make  string `json:"make"`
	Model string `json:"model"`
	Year  int    `json:"year"`
}

type serviceTypeSummaryResponse struct {
	ID              string `json:"id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	DurationMinutes int    `json:"duration_minutes"`
	RequiredSkill   string `json:"required_skill"`
	RequiredBayType string `json:"required_bay_type"`
}

type serviceBaySummaryResponse struct {
	ID      string `json:"id"`
	Code    string `json:"code"`
	BayType string `json:"bay_type"`
}

type technicianSummaryResponse struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Skills []string `json:"skills"`
}

type appointmentListResponse struct {
	Data       []appointmentDetailResponse `json:"data"`
	Pagination paginationResponse          `json:"pagination"`
}

type paginationResponse struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
	Total  int `json:"total"`
}

func toAppointmentDetailResponse(appt domain.Appointment) appointmentDetailResponse {
	skills := appt.Technician.Skills
	if skills == nil {
		skills = []string{}
	}

	return appointmentDetailResponse{
		ID:        appt.ID.String(),
		Status:    string(appt.Status),
		StartTime: appt.StartTime.UTC().Format(time.RFC3339Nano),
		EndTime:   appt.EndTime.UTC().Format(time.RFC3339Nano),
		Workshop: workshopSummaryResponse{
			ID:        appt.Workshop.ID.String(),
			Name:      appt.Workshop.Name,
			Timezone:  appt.Workshop.Timezone,
			OpenTime:  appt.Workshop.OpenTime,
			CloseTime: appt.Workshop.CloseTime,
		},
		Customer: customerSummaryResponse{
			ID:    appt.Customer.ID.String(),
			Name:  appt.Customer.Name,
			Email: appt.Customer.Email,
			Phone: appt.Customer.Phone,
		},
		Vehicle: vehicleSummaryResponse{
			ID:    appt.Vehicle.ID.String(),
			VIN:   appt.Vehicle.VIN,
			Make:  appt.Vehicle.Make,
			Model: appt.Vehicle.Model,
			Year:  appt.Vehicle.Year,
		},
		ServiceType: serviceTypeSummaryResponse{
			ID:              appt.ServiceType.ID.String(),
			Code:            appt.ServiceType.Code,
			Name:            appt.ServiceType.Name,
			DurationMinutes: appt.ServiceType.DurationMinutes,
			RequiredSkill:   appt.ServiceType.RequiredSkill,
			RequiredBayType: string(appt.ServiceType.RequiredBayType),
		},
		ServiceBay: serviceBaySummaryResponse{
			ID:      appt.ServiceBay.ID.String(),
			Code:    appt.ServiceBay.Code,
			BayType: string(appt.ServiceBay.BayType),
		},
		Technician: technicianSummaryResponse{
			ID:     appt.Technician.ID.String(),
			Name:   appt.Technician.Name,
			Skills: skills,
		},
		CreatedAt: appt.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}
