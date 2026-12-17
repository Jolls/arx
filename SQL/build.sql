-- build: one manufacturing build event — consume components, produce output (#675).
-- Part of the #568 lot control epic. Each row records building `qty` of the output
-- part (`part_id`) from its `bom` component lines. The build handler writes, in one
-- transaction: an inventory_transaction 'issue' row per component consumed and one
-- 'receipt' row for the output produced (see recordInventoryTxn), keeping
-- part.stock_on_hand in sync on both sides.
-- output_lot_id is a nullable placeholder for the produced lot; lot control is a
-- later PR in the epic, so there is no lot table or FK yet.
-- Requires part to exist first (FK on part_id).

-- trace_id_seq (#420): one id space shared by lot, unit and build, so a bare number names
-- exactly one record (a scanned 42 is never both lot 42 and build 42). Drawn by the id
-- default on all three tables; this file is first of the three in run order. The app login
-- needs GRANT USAGE ON SEQUENCE trace_id_seq (SCHEMA.md#database-privileges).
CREATE SEQUENCE IF NOT EXISTS trace_id_seq AS integer START WITH 1 INCREMENT BY 1 NO CYCLE;

DROP TABLE IF EXISTS build CASCADE;

CREATE TABLE build (
  id             INTEGER       PRIMARY KEY DEFAULT nextval('trace_id_seq'),  -- Shared with lot.id and unit.id (#420).
  part_id        INTEGER       NOT NULL,                          -- FK to part.id (output/parent part built).
  output_lot_id  INTEGER       NULL,                              -- Produced lot; wired to lot table in a later PR (#568).
  qty            NUMERIC(15,5) NOT NULL DEFAULT 1,                -- Number of output parts built.
  build_date     DATE          NOT NULL,                          -- User's local day, supplied by the app (#265, #279).
  username       VARCHAR(128)  NOT NULL DEFAULT '',               -- App user login handle.
  note           TEXT,                                            -- Optional free-text comment.
  created_at     TIMESTAMPTZ   NOT NULL DEFAULT now()
);

ALTER TABLE build ADD CONSTRAINT FK_build_part FOREIGN KEY (part_id) REFERENCES part (id);
CREATE INDEX IX_build_output_lot_id ON build (output_lot_id);  -- fk_build_output_lot (#520).
CREATE INDEX IX_build_part ON build (part_id, build_date);

-- FK_inv_txn_build (inventory_transaction.build_id → build.id, #677) is added here,
-- after build is created, so inventory_transaction can be created first in run order.
ALTER TABLE inventory_transaction ADD CONSTRAINT FK_inv_txn_build FOREIGN KEY (build_id) REFERENCES build (id);
