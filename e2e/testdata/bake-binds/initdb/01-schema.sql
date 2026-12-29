-- 公式の mysql の初期化スクリプトとして、MYSQL_DATABASE（app）に表を作り、1 行目を入れる。
CREATE TABLE bake_items (id INT PRIMARY KEY, name VARCHAR(32) NOT NULL);
INSERT INTO bake_items (id, name) VALUES (1, 'schema');
