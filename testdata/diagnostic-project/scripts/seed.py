import sqlite3


def seed(path):
    conn = sqlite3.connect(path)
    conn.execute("create table users(id integer)")
    return conn
