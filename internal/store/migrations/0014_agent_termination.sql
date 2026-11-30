ALTER TABLE agent_messages ADD COLUMN termination_reason TEXT NOT NULL DEFAULT '';

-- Preserve the presentation of stops recorded before termination reasons existed.
UPDATE agent_messages SET termination_reason = 'stopped'
WHERE role = 'assistant' AND content = '（已停止，这一轮没有给出结论。）' AND tool_calls = '';
