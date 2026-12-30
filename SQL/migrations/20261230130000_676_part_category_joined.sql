-- ASM and MFG descriptions: permanently joined (welded, glued) assemblies are MFG (#676).
-- Only descriptions that still have the built-in text (ASM from #671, MFG from #673) change; edited
-- and blank ones stay.
--
-- Not breaking (no schema_version bump): rows only. Arx reads the categories at startup, so restart
-- it to see the new text.
-- Idempotent. Applied by the migrate runner (arx_go/cmd/migrate, #91), one transaction per file.

-- +goose Up
-- +goose StatementBegin

UPDATE part_category pc
SET description = d.new_text, updated_at = now()
FROM (VALUES
  ('ASM', 'Built in-house by putting together the parts on its BOM.',
          'Built in-house by putting together the parts on its BOM. Can be taken apart again.'),
  ('MFG', 'Part made or modified from our own material, which is on its BOM. Includes work a vendor does on material we supply.',
          'Part made, modified or permanently joined (welded, glued) from our own material or parts, which are on its BOM. Includes work a vendor does on what we supply.')
) d(code, old_text, new_text)
WHERE pc.code = d.code AND pc.description = d.old_text;

-- +goose StatementEnd
