-- Keep one stable share ID per audience. If duplicates disagree, keep the narrower permission.
UPDATE user_shares AS editor SET permission = 'VIEWER'
WHERE editor.permission = 'EDITOR'
  AND EXISTS (
    SELECT 1 FROM user_shares AS viewer
    WHERE viewer.node_id = editor.node_id AND viewer.owner_id = editor.owner_id
      AND viewer.is_family_wide = editor.is_family_wide AND viewer.recipient_id IS editor.recipient_id
      AND viewer.permission = 'VIEWER'
  );

DELETE FROM user_shares
WHERE id NOT IN (
  SELECT MIN(id) FROM user_shares GROUP BY node_id, owner_id, is_family_wide, recipient_id
);

CREATE UNIQUE INDEX idx_user_shares_unique_recipient
ON user_shares(node_id, owner_id, recipient_id) WHERE is_family_wide = 0;

CREATE UNIQUE INDEX idx_user_shares_unique_family
ON user_shares(node_id, owner_id) WHERE is_family_wide = 1;
