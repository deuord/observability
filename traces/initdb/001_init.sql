-- traces 阶段示例订单库：首次启动由 mysql 镜像的 /docker-entrypoint-initdb.d 执行
CREATE TABLE IF NOT EXISTS orders (
  id         VARCHAR(32)  PRIMARY KEY,
  amount     INT          NOT NULL,
  status     VARCHAR(16)  NOT NULL,
  created_at DATETIME     NOT NULL
);

INSERT IGNORE INTO orders (id, amount, status, created_at) VALUES
  ('1', 99,  'PAID',     '2026-12-01 10:00:00'),
  ('2', 199, 'CREATED',  '2026-12-02 11:30:00');
