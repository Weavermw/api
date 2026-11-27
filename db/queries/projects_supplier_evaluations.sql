-- Phase 4 (doc 13, 15): supplier evaluations.
--
-- An evaluation is a nested resource of a supplier, so company_id appears in
-- the WHERE of every statement, reads and writes alike: an evaluation of
-- another tenant's supplier must never be reachable, and the join back to the
-- supplier is what lets the report average a supplier's ratings.

-- name: CreateSupplierEvaluation :execresult
INSERT INTO supplier_evaluations (
  public_id, company_id, supplier_id, evaluated_by_user_id, evaluation_date,
  period_from, period_to, quality_score, delivery_score, price_score,
  service_score, overall_score, notes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSupplierEvaluationByPublicID :one
SELECT * FROM supplier_evaluations
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: ListSupplierEvaluations :many
SELECT e.*, CONCAT(u.first_name, ' ', u.last_name) AS evaluator_name
FROM supplier_evaluations e
JOIN users u ON u.id = e.evaluated_by_user_id
WHERE e.company_id = sqlc.arg('company_id') AND e.supplier_id = sqlc.arg('supplier_id')
ORDER BY e.evaluation_date DESC, e.id DESC
LIMIT ? OFFSET ?;

-- name: CountSupplierEvaluations :one
SELECT COUNT(*) AS total
FROM supplier_evaluations
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id');

-- name: SupplierEvaluationAverages :one
SELECT
  COALESCE(AVG(quality_score), 0) AS avg_quality,
  COALESCE(AVG(delivery_score), 0) AS avg_delivery,
  COALESCE(AVG(price_score), 0) AS avg_price,
  COALESCE(AVG(service_score), 0) AS avg_service,
  COALESCE(AVG(overall_score), 0) AS avg_overall,
  COUNT(*) AS total
FROM supplier_evaluations
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id');
