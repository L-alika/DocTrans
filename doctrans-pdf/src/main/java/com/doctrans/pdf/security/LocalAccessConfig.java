package com.doctrans.pdf.security;

import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.context.annotation.Configuration;
import org.springframework.web.servlet.config.annotation.InterceptorRegistry;
import org.springframework.web.servlet.config.annotation.WebMvcConfigurer;

/**
 * 本机访问控制注册
 *
 * 默认覆盖全部 /api/** 接口与 /pdf/record/**（含上传、目录转换、批量复制、
 * 记录增删、日志等文件类接口），避免新增接口漏配鉴权。
 * 仅授权状态查询/激活接口（/api/license/status、validate、mac-addresses、activate）
 * 因桌面端授权页需要匿名访问而放行；授权码生成/解绑仍在拦截范围内。
 *
 * @author Alika
 */
@Configuration
public class LocalAccessConfig implements WebMvcConfigurer {

    @Autowired
    private LocalAccessInterceptor localAccessInterceptor;

    @Override
    public void addInterceptors(InterceptorRegistry registry) {
        registry.addInterceptor(localAccessInterceptor)
                .addPathPatterns("/api/**", "/pdf/record/**")
                .excludePathPatterns(
                        "/api/license/status",
                        "/api/license/validate",
                        "/api/license/mac-addresses",
                        "/api/license/activate"
                );
    }
}
