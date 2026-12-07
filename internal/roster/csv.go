package roster

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strings"

	"exam-platform/internal/domain"
)

type Warning struct {
	Row           int
	AccountNumber string
	Message       string
}

type Result struct {
	Students []domain.Student
	Warnings []Warning
}

func Parse(input io.Reader) (Result, error) {
	r := csv.NewReader(input)
	header, err := r.Read()
	if err != nil {
		return Result{}, fmt.Errorf("read roster header: %w", err)
	}
	index, err := columns(header)
	if err != nil {
		return Result{}, err
	}
	students, warnings, err := readStudents(r, index)
	if err != nil {
		return Result{}, err
	}
	if len(students) == 0 {
		return Result{}, fmt.Errorf("roster contains no usable student accounts")
	}
	return Result{Students: byAccount(students), Warnings: warnings}, nil
}

// columns is where each column of header is, by its name in lower case. A column may appear once, and every column a
// student needs must be there.
func columns(header []string) (map[string]int, error) {
	index := make(map[string]int, len(header))
	for i, name := range header {
		if i == 0 {
			name = strings.TrimPrefix(name, "\ufeff") // spreadsheets add a byte order mark to "CSV UTF-8" exports
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if _, exists := index[name]; exists {
			return nil, fmt.Errorf("duplicate roster column %q", name)
		}
		index[name] = i
	}
	for _, name := range []string{"canvas_id", "account_number", "name", "email", "sis_user_id"} {
		if _, ok := index[name]; !ok {
			return nil, fmt.Errorf("roster CSV missing required column %q", name)
		}
	}
	return index, nil
}

// readStudents reads the rows after the header, by account. A row without an account is skipped and a repeated account is
// replaced by its last row, each with a warning.
func readStudents(r *csv.Reader, index map[string]int) (map[string]domain.Student, []Warning, error) {
	students := make(map[string]domain.Student)
	var warnings []Warning
	for {
		row, err := r.Read()
		if err == io.EOF {
			return students, warnings, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("parse roster CSV: %w", err)
		}
		line, _ := r.FieldPos(0)
		get := func(name string) string { return strings.TrimSpace(row[index[name]]) }
		account := get("account_number")
		if account == "" {
			warnings = append(warnings, Warning{Row: line, Message: "empty account_number; skipped"})
			continue
		}
		if _, exists := students[account]; exists {
			warnings = append(warnings, Warning{Row: line, AccountNumber: account, Message: "duplicate account_number; last row wins"})
		}
		students[account] = domain.Student{AccountNumber: account, CanvasID: get("canvas_id"), Name: get("name"), Email: get("email"), SISUserID: get("sis_user_id")}
	}
}

// byAccount is the students in the order of their accounts.
func byAccount(students map[string]domain.Student) []domain.Student {
	accounts := make([]string, 0, len(students))
	for account := range students {
		accounts = append(accounts, account)
	}
	sort.Strings(accounts)
	var sorted []domain.Student
	for _, account := range accounts {
		sorted = append(sorted, students[account])
	}
	return sorted
}
