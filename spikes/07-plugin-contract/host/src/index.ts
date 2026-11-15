// 入口只做一次动态导入，给共享模块的协商留出异步边界。CSP 违规在最早的时机开始记录。
import './csp-probe';

void import('./bootstrap');
