SET NAMES utf8mb4;

INSERT INTO customers (id, name, email, phone) VALUES
  (1, '张三', 'zhangsan@example.com', '13800000001'),
  (2, '李四', 'lisi@example.com', '13800000002'),
  (3, '王五', 'wangwu@example.com', '13800000003');

INSERT INTO products (id, name, price_cents, stock) VALUES
  (1, '机械键盘', 29900, 50),
  (2, '无线鼠标', 12900, 100),
  (3, '显示器支架', 19900, 30),
  (4, 'USB-C 扩展坞', 39900, 20),
  (5, '降噪耳机', 89900, 15);

INSERT INTO orders (id, customer_id, status, total_cents, remark) VALUES
  (1, 1, 'PAID', 29900, '示例订单：已付款'),
  (2, 2, 'CREATED', 32800, '示例订单：待付款');

INSERT INTO order_items (order_id, product_id, quantity, unit_price_cents) VALUES
  (1, 1, 1, 29900),
  (2, 2, 1, 12900),
  (2, 3, 1, 19900);
