-- Find the active users.
SELECT u.id, u.name, COUNT(o.id) AS orders
FROM users u
LEFT JOIN orders o ON o.user_id = u.id
WHERE u.active = TRUE AND u.created_at > '2024-01-01'
GROUP BY u.id, u.name /* grouped */
ORDER BY orders DESC
LIMIT 10;
CREATE TABLE notes (id SERIAL PRIMARY KEY, body TEXT NOT NULL);
INSERT INTO notes (body) VALUES ('hello');
