ALTER TABLE loan_repayments DROP FOREIGN KEY fk_lr_run_item;
ALTER TABLE task_payments DROP FOREIGN KEY fk_tp_run_item;
ALTER TABLE piecework_entries DROP FOREIGN KEY fk_pw_run_item;
ALTER TABLE attendance_records DROP FOREIGN KEY fk_att_locked_run;
ALTER TABLE employment_contracts DROP FOREIGN KEY fk_contract_final_run;
DROP TABLE payroll_adjustments;
DROP TABLE payroll_item_lines;
DROP TABLE payroll_run_items;
DROP TABLE payroll_runs;
