-- name: InsertDemoRequest :exec
INSERT INTO demo_requests (company_name, contact_name, email, phone, project_size, message)
VALUES (?, ?, ?, ?, ?, ?);
