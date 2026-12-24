#!/usr/bin/env python3
"""四表 CRUD 接口的端到端冒烟测试：真实打 HTTP，校验统一响应、分页、订单金额与状态规则。

用法：python3 scripts/smoke_crud.py http://localhost:8080   # logs（Gin + GORM Gen）
      python3 scripts/smoke_crud.py http://localhost:8081   # traces（同一套 API + OTel）
只依赖 Python 标准库；每次运行使用带时间戳后缀的客户和商品，可重复执行。"""

import json
import re
import sys
import time
import urllib.error
import urllib.request
from urllib.parse import quote

BASE = sys.argv[1].rstrip("/") if len(sys.argv) > 1 else "http://localhost:8080"
PASS = 0


def check(cond, msg):
    global PASS
    if not cond:
        raise AssertionError(msg)
    PASS += 1


def call(method, path, body=None, expect=200):
    data = None if body is None else json.dumps(body, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            status = resp.status
            raw = resp.read().decode("utf-8")
            headers = resp.headers
    except urllib.error.HTTPError as e:
        status = e.code
        raw = e.read().decode("utf-8")
        headers = e.headers
    try:
        payload = json.loads(raw) if raw else None
    except json.JSONDecodeError:
        payload = raw
    if status != expect:
        raise AssertionError(f"{method} {path} want {expect} got {status}: {raw[:300]}")
    check(isinstance(payload, dict) and "code" in payload and "message" in payload, f"unified envelope: {raw[:200]}")
    if expect < 300:
        check(payload["code"] == 0 and "data" in payload, f"success code=0 with data: {payload}")
    else:
        check(payload["code"] == status and payload["message"], f"error code/message: {payload}")
    trace_id = headers.get("X-Trace-Id", "")
    check(bool(re.fullmatch(r"[0-9a-f]{32}", trace_id)), f"X-Trace-ID header: {trace_id!r}")
    check(bool(headers.get("X-Request-Id", "")), "X-Request-ID header missing")
    return payload.get("data") if isinstance(payload, dict) else None


def main():
    suffix = str(int(time.time() * 1000))
    # ---------- 健康检查 ----------
    h = call("GET", "/api/health")
    check(h.get("status") == "ok", f"health: {h}")

    # ---------- 客户 CRUD ----------
    email = f"qa+{suffix}@example.com"
    c1 = call("POST", "/api/customers", {"name": "测试客户A", "email": email, "phone": "13900000000"}, expect=201)
    cid = c1["id"]
    check(c1["name"] == "测试客户A" and c1["email"] == email and c1["phone"] == "13900000000", f"create customer echo: {c1}")
    check(not c1["created_at"].startswith("0001-") and c1["created_at"] == c1["updated_at"], f"create customer timestamps: {c1}")
    call("POST", "/api/customers", {"name": "重复", "email": email.upper()}, expect=409)
    call("POST", "/api/customers", {"name": "", "email": f"x{suffix}@example.com"}, expect=400)
    call("POST", "/api/customers", {"name": "x", "email": "not-an-email"}, expect=400)
    call("POST", "/api/customers", {"name": "x"}, expect=400)

    got = call("GET", f"/api/customers/{cid}")
    check(got["id"] == cid, "get customer")
    listed = call("GET", f"/api/customers?keyword={quote(email, safe='')}&page=1&page_size=5")
    check(any(c["id"] == cid for c in listed["items"]) and listed["total"] == 1 and listed["page"] == 1 and listed["page_size"] == 5, f"search/paginate customers: {listed}")
    upd = call("PUT", f"/api/customers/{cid}", {"name": "测试客户A改", "email": email, "phone": "13900000001"})
    check(upd["name"] == "测试客户A改" and upd["phone"] == "13900000001", f"update customer: {upd}")
    c2 = call("POST", "/api/customers", {"name": "待删除客户", "email": f"del+{suffix}@example.com"}, expect=201)
    check(c2.get("phone") == "", f"optional phone defaults to empty: {c2}")
    call("PUT", f"/api/customers/{cid}", {"name": "测试客户A改", "email": c2["email"]}, expect=409)
    call("GET", "/api/customers/999999", expect=404)
    call("GET", "/api/customers/abc", expect=400)
    call("PUT", "/api/customers/999999", {"name": "x", "email": f"z{suffix}@example.com"}, expect=404)
    deleted = call("DELETE", f"/api/customers/{c2['id']}")
    check(deleted["id"] == c2["id"], f"delete customer result: {deleted}")
    call("GET", f"/api/customers/{c2['id']}", expect=404)
    call("DELETE", f"/api/customers/{c2['id']}", expect=404)

    # ---------- 商品 CRUD ----------
    pa = call("POST", "/api/products", {"name": f"测试商品A-{suffix}", "price_cents": 1000, "stock": 10}, expect=201)
    pb = call("POST", "/api/products", {"name": f"测试商品B-{suffix}", "price_cents": 2500, "stock": 5}, expect=201)
    pc = call("POST", "/api/products", {"name": f"测试商品C-{suffix}", "price_cents": 3000, "stock": 7}, expect=201)
    pa_id, pb_id, pc_id = pa["id"], pb["id"], pc["id"]
    check(not pa["created_at"].startswith("0001-"), f"product timestamps: {pa}")
    call("POST", "/api/products", {"name": "bad", "price_cents": 0, "stock": 1}, expect=400)
    call("POST", "/api/products", {"name": "bad", "price_cents": 100, "stock": -1}, expect=400)
    call("POST", "/api/products", {"name": "bad"}, expect=400)
    call("POST", "/api/products", {"name": "", "price_cents": 100, "stock": 1}, expect=400)
    pa = call("PUT", f"/api/products/{pa_id}", {"name": pa["name"], "price_cents": 1300, "stock": 9})
    check(pa["price_cents"] == 1300 and pa["stock"] == 9, f"update product: {pa}")
    plist = call("GET", f"/api/products?keyword={suffix}&page=1&page_size=2")
    check(plist["total"] == 3 and len(plist["items"]) == 2 and plist["page_size"] == 2, f"search/paginate products: {plist}")
    plist = call("GET", f"/api/products?keyword={suffix}&page=2&page_size=2")
    check(plist["total"] == 3 and len(plist["items"]) == 1, f"products page 2: {plist}")
    call("GET", "/api/products/999999", expect=404)
    call("PUT", "/api/products/999999", {"name": "x", "price_cents": 100, "stock": 1}, expect=404)

    def order(oid):
        return call("GET", f"/api/orders/{oid}")

    # ---------- 创建订单：校验 + 重名明细拒绝 + 金额快照 ----------
    call("POST", "/api/orders", {"customer_id": cid, "items": []}, expect=400)
    call("POST", "/api/orders", {"customer_id": 999999, "items": [{"product_id": pa_id, "quantity": 1}]}, expect=404)
    call("POST", "/api/orders", {"customer_id": cid, "items": [{"product_id": 999999, "quantity": 1}]}, expect=404)
    call("POST", "/api/orders", {"customer_id": cid, "items": [{"product_id": pa_id, "quantity": 0}]}, expect=400)
    call("POST", "/api/orders", {"customer_id": cid, "items": [{"product_id": pa_id, "quantity": 1}, {"product_id": pa_id, "quantity": 1}]}, expect=400)
    check(call("GET", f"/api/orders?customer_id={cid}")["total"] == 0, "failed order creation must roll back")

    o1 = call("POST", "/api/orders", {"customer_id": cid, "remark": "冒烟测试", "items": [{"product_id": pa_id, "quantity": 2}, {"product_id": pb_id, "quantity": 1}]}, expect=201)
    o1_id = o1["id"]
    check(o1["status"] == "CREATED" and o1["total_cents"] == 2 * 1300 + 2500, f"order total: {o1}")
    check(o1["customer_id"] == cid and o1["remark"] == "冒烟测试", f"order fields: {o1}")
    check(len(o1["items"]) == 2 and {it["product_id"] for it in o1["items"]} == {pa_id, pb_id}, f"initial items: {o1}")
    check(all(it["quantity"] * it["unit_price_cents"] > 0 for it in o1["items"]), f"item snapshot: {o1}")
    ia = next(it["id"] for it in o1["items"] if it["product_id"] == pa_id)
    ib = next(it["id"] for it in o1["items"] if it["product_id"] == pb_id)

    # 改商品价格后，已下单的单价快照与总价不变；然后恢复价格
    call("PUT", f"/api/products/{pa_id}", {"name": pa["name"], "price_cents": 5000, "stock": 9})
    o = order(o1_id)
    check(o["total_cents"] == 5100 and next(it for it in o["items"] if it["id"] == ia)["unit_price_cents"] == 1300, "order keeps price snapshot after product price change")
    call("PUT", f"/api/products/{pa_id}", {"name": pa["name"], "price_cents": 1300, "stock": 9})

    lst = call("GET", f"/api/orders?status=CREATED&customer_id={cid}&page=1&page_size=10")
    check(lst["total"] == 1 and lst["items"][0]["id"] == o1_id and "items" not in lst["items"][0], f"filter orders: {lst}")
    call("GET", "/api/orders?customer_id=abc", expect=400)
    call("GET", "/api/orders/999999", expect=404)

    # ---------- 明细：新增 / 改数量 / 删除 / 重算金额 ----------
    call("POST", f"/api/orders/{o1_id}/items", {"product_id": pa_id, "quantity": 1}, expect=409)
    call("POST", f"/api/orders/{o1_id}/items", {"product_id": 999999, "quantity": 1}, expect=404)
    call("POST", "/api/orders/999999/items", {"product_id": pc_id, "quantity": 1}, expect=404)
    call("POST", f"/api/orders/{o1_id}/items", {"product_id": pc_id, "quantity": 0}, expect=400)
    o = call("POST", f"/api/orders/{o1_id}/items", {"product_id": pc_id, "quantity": 2})
    ic = next(it["id"] for it in o["items"] if it["product_id"] == pc_id)
    check(len(o["items"]) == 3 and o["total_cents"] == 2 * 1300 + 2500 + 2 * 3000, f"after add pc: {o}")
    o = call("PUT", f"/api/orders/{o1_id}/items/{ia}", {"quantity": 3})
    check(next(it for it in o["items"] if it["id"] == ia)["quantity"] == 3 and o["total_cents"] == 2 * 1300 + 2500 + 2 * 3000 + 1300, f"update item qty: {o}")
    call("PUT", f"/api/orders/{o1_id}/items/{ia}", {"quantity": 0}, expect=400)
    call("PUT", f"/api/orders/{o1_id}/items/999999", {"quantity": 1}, expect=404)
    call("PUT", f"/api/orders/999999/items/{ia}", {"quantity": 1}, expect=404)
    o = call("DELETE", f"/api/orders/{o1_id}/items/{ib}")
    check([it["id"] for it in o["items"]] == [ia, ic] and o["total_cents"] == 3 * 1300 + 2 * 3000, f"after remove pb: {o}")
    o = call("DELETE", f"/api/orders/{o1_id}/items/{ic}")
    check([it["id"] for it in o["items"]] == [ia] and o["total_cents"] == 3 * 1300, f"after remove pc: {o}")
    call("DELETE", f"/api/orders/{o1_id}/items/{ic}", expect=404)
    call("DELETE", f"/api/orders/{o1_id}/items/999999", expect=404)

    # 临时订单：最后一行明细也可以被删除（金额归零），CREATED 订单可删
    ot = call("POST", "/api/orders", {"customer_id": cid, "items": [{"product_id": pb_id, "quantity": 1}]}, expect=201)
    ot_item = ot["items"][0]["id"]
    o = call("DELETE", f"/api/orders/{ot['id']}/items/{ot_item}")
    check(o["items"] == [] and o["total_cents"] == 0, f"last item can be removed: {o}")
    o = call("DELETE", f"/api/orders/{ot['id']}")
    check(o["id"] == ot["id"], "delete CREATED order")
    call("GET", f"/api/orders/{ot['id']}", expect=404)
    call("DELETE", f"/api/orders/{ot['id']}", expect=404)

    # ---------- 订单状态规则 ----------
    call("PUT", f"/api/orders/{o1_id}", {"status": "bogus"}, expect=400)
    call("PUT", f"/api/orders/{o1_id}", {"remark": "missing status"}, expect=400)
    call("PUT", f"/api/orders/{o1_id}", {"status": "paid"}, expect=400)
    call("PUT", f"/api/orders/{o1_id}", {"status": "SHIPPED"}, expect=409)
    call("PUT", "/api/orders/999999", {"status": "PAID"}, expect=404)
    o = call("PUT", f"/api/orders/{o1_id}", {"status": "PAID", "remark": "已付款"})
    check(o["status"] == "PAID" and o["remark"] == "已付款" and o["total_cents"] == 3900, f"pay order: {o}")
    o = call("PUT", f"/api/orders/{o1_id}", {"status": "PAID", "remark": "已付款"})
    check(o["status"] == "PAID", "same status update is idempotent")
    call("PUT", f"/api/orders/{o1_id}", {"status": "CREATED", "remark": "已付款"}, expect=409)
    call("POST", f"/api/orders/{o1_id}/items", {"product_id": pb_id, "quantity": 1}, expect=409)
    call("PUT", f"/api/orders/{o1_id}/items/{ia}", {"quantity": 2}, expect=409)
    call("DELETE", f"/api/orders/{o1_id}/items/{ia}", expect=409)
    call("DELETE", f"/api/orders/{o1_id}", expect=409)
    call("PUT", f"/api/orders/{o1_id}", {"status": "CANCELLED", "remark": "已付款"}, expect=409)
    o = call("PUT", f"/api/orders/{o1_id}", {"status": "SHIPPED", "remark": "已发货"})
    check(o["status"] == "SHIPPED" and o["remark"] == "已发货" and len(o["items"]) == 1, f"ship order: {o}")
    call("PUT", f"/api/orders/{o1_id}", {"status": "CANCELLED"}, expect=409)
    call("DELETE", f"/api/orders/{o1_id}", expect=409)

    # ---------- 取消订单可删；CREATED / CANCELLED 以外的订单不可删 ----------
    o2 = call("POST", "/api/orders", {"customer_id": cid, "items": [{"product_id": pa_id, "quantity": 1}]}, expect=201)
    o2_id = o2["id"]
    o = call("PUT", f"/api/orders/{o2_id}", {"status": "CANCELLED"})
    check(o["status"] == "CANCELLED" and len(o["items"]) == 1, f"cancel order: {o}")
    call("PUT", f"/api/orders/{o2_id}", {"status": "PAID"}, expect=409)
    call("PUT", f"/api/orders/{o2_id}", {"status": "CREATED"}, expect=409)
    o = call("DELETE", f"/api/orders/{o2_id}")
    check(o["id"] == o2_id, "delete CANCELLED order")
    call("GET", f"/api/orders/{o2_id}", expect=404)

    # ---------- 列表过滤 + 引用完整性 ----------
    lst = call("GET", f"/api/orders?status=SHIPPED&customer_id={cid}")
    check(lst["total"] == 1 and lst["items"][0]["id"] == o1_id, f"filter shipped: {lst}")
    lst = call("GET", f"/api/orders?status=CANCELLED&customer_id={cid}")
    check(lst["total"] == 0 and lst["items"] == [], f"filter cancelled after delete: {lst}")
    lst = call("GET", f"/api/orders?customer_id={cid}&page=1&page_size=1")
    check(lst["total"] == 1 and len(lst["items"]) == 1 and lst["page_size"] == 1, f"orders pagination: {lst}")
    call("DELETE", f"/api/customers/{cid}", expect=409)
    call("DELETE", f"/api/products/{pa_id}", expect=409)
    o = call("DELETE", f"/api/products/{pc_id}")
    check(o["id"] == pc_id, "delete unreferenced product C")
    call("GET", f"/api/products/{pc_id}", expect=404)
    o = call("DELETE", f"/api/products/{pb_id}")
    check(o["id"] == pb_id, "delete unreferenced product B")
    call("DELETE", "/api/products/999999", expect=404)
    call("DELETE", "/api/customers/999999", expect=404)
    call("GET", "/api/not-a-route", expect=404)

    print(f"OK {BASE}: {PASS} checks passed")


if __name__ == "__main__":
    main()
