# agent 替身的镜像。二进制在宿主机上静态编译后拷入，不拉任何基础镜像。
FROM scratch
COPY bin/agent /agent
USER 65532:65532
ENTRYPOINT ["/agent"]
