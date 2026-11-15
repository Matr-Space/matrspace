"""TCP 转发（只为 S3 原型）：在虚拟机网段的网关地址上监听，把主机 agent 的出站连接转到管理集群的 apiserver。

docker 29 在 raw 表里丢弃从别的网卡直接发往容器地址的包，虚拟机连不到 kind 节点的地址，
所以在服务器上转一道。TLS 不在这里终止，agent 仍按管理集群的 CA 校验证书。
用法：python3 -I relay.py <监听地址> <监听端口> <目标地址> <目标端口>
"""
import asyncio
import sys


async def pipe(reader, writer):
    try:
        while True:
            data = await reader.read(65536)
            if not data:
                break
            writer.write(data)
            await writer.drain()
    except (ConnectionError, asyncio.CancelledError):
        pass
    finally:
        try:
            writer.close()
        except Exception:
            pass


async def handle(client_reader, client_writer, dst_host, dst_port):
    try:
        upstream_reader, upstream_writer = await asyncio.open_connection(dst_host, dst_port)
    except OSError:
        client_writer.close()
        return
    await asyncio.gather(pipe(client_reader, upstream_writer), pipe(upstream_reader, client_writer))


async def main():
    listen_host, listen_port, dst_host, dst_port = sys.argv[1], int(sys.argv[2]), sys.argv[3], int(sys.argv[4])
    server = await asyncio.start_server(
        lambda r, w: handle(r, w, dst_host, dst_port), listen_host, listen_port)
    async with server:
        await server.serve_forever()


asyncio.run(main())
