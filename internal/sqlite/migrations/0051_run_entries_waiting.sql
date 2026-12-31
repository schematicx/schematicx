-- The tools entries holding a call that waits for its answer, which an answer looks its call up among: few at any time,
-- however long the run. encoding/json writes the flag as "waiting":true, and only outside a string.
CREATE INDEX run_entries_waiting ON run_entries (run_id, seq)
WHERE kind = 'tools' AND instr(data, '"waiting":true') > 0;
