package com.doctrans.pdf.security;

import org.junit.jupiter.api.Test;
import org.springframework.mock.web.MockHttpServletRequest;
import org.springframework.mock.web.MockHttpServletResponse;
import org.springframework.web.servlet.config.annotation.InterceptorRegistration;
import org.springframework.web.servlet.config.annotation.InterceptorRegistry;

import java.lang.reflect.Field;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 本机访问控制：鉴权覆盖范围与拦截器行为。
 * 覆盖范围默认全覆盖 /api/**，仅授权查询/激活接口放行，
 * 防止新增文件类接口漏配鉴权（此前 /api/pdf 上传/转换等接口无拦截）。
 */
class LocalAccessInterceptorTest {

    @Test
    void configCoversAllApiAndRecordPathsExceptLicenseAnonymous() throws Exception {
        LocalAccessConfig config = new LocalAccessConfig();
        Field interceptorField = LocalAccessConfig.class.getDeclaredField("localAccessInterceptor");
        interceptorField.setAccessible(true);
        interceptorField.set(config, new LocalAccessInterceptor());

        InterceptorRegistry registry = new InterceptorRegistry();
        config.addInterceptors(registry);

        Field registrationsField = InterceptorRegistry.class.getDeclaredField("registrations");
        registrationsField.setAccessible(true);
        @SuppressWarnings("unchecked")
        List<InterceptorRegistration> registrations =
                (List<InterceptorRegistration>) registrationsField.get(registry);
        assertEquals(1, registrations.size());

        InterceptorRegistration registration = registrations.get(0);
        Field includeField = InterceptorRegistration.class.getDeclaredField("includePatterns");
        includeField.setAccessible(true);
        @SuppressWarnings("unchecked")
        List<String> include = (List<String>) includeField.get(registration);
        assertTrue(include.contains("/api/**"), "应默认覆盖全部 /api/** 接口");
        assertTrue(include.contains("/pdf/record/**"));

        Field excludeField = InterceptorRegistration.class.getDeclaredField("excludePatterns");
        excludeField.setAccessible(true);
        @SuppressWarnings("unchecked")
        List<String> exclude = (List<String>) excludeField.get(registration);
        assertTrue(exclude.contains("/api/license/status"));
        assertTrue(exclude.contains("/api/license/activate"));
        assertFalse(exclude.contains("/api/license/generate"), "授权码生成不得放行");
        assertFalse(exclude.contains("/api/license/unbind"), "授权解绑不得放行");
    }

    @Test
    void tokenConfiguredRejectsMissingTokenAndAcceptsValid() throws Exception {
        LocalAccessInterceptor interceptor = interceptorWithToken("secret-token");

        MockHttpServletRequest noToken = request("POST", "/api/pdf/convert-directory", "127.0.0.1");
        MockHttpServletResponse denied = new MockHttpServletResponse();
        assertFalse(interceptor.preHandle(noToken, denied, new Object()));
        assertEquals(401, denied.getStatus());

        MockHttpServletRequest withToken = request("POST", "/api/pdf/convert-directory", "127.0.0.1");
        withToken.addHeader(LocalAccessInterceptor.TOKEN_HEADER, "secret-token");
        assertTrue(interceptor.preHandle(withToken, new MockHttpServletResponse(), new Object()));
    }

    @Test
    void noTokenRejectsRemoteAndCrossSite() throws Exception {
        LocalAccessInterceptor interceptor = interceptorWithToken("");

        MockHttpServletRequest remote = request("POST", "/api/pdf/upload", "192.168.1.10");
        assertFalse(interceptor.preHandle(remote, new MockHttpServletResponse(), new Object()));

        MockHttpServletRequest crossSite = request("POST", "/api/pdf/convert-directory", "127.0.0.1");
        crossSite.addHeader("Origin", "https://evil.example.com");
        crossSite.addHeader("Host", "localhost:8139");
        assertFalse(interceptor.preHandle(crossSite, new MockHttpServletResponse(), new Object()));

        MockHttpServletRequest loopback = request("GET", "/api/pdf/records", "127.0.0.1");
        assertTrue(interceptor.preHandle(loopback, new MockHttpServletResponse(), new Object()));
    }

    private LocalAccessInterceptor interceptorWithToken(String token) throws Exception {
        LocalAccessInterceptor interceptor = new LocalAccessInterceptor();
        Field field = LocalAccessInterceptor.class.getDeclaredField("configuredToken");
        field.setAccessible(true);
        field.set(interceptor, token);
        return interceptor;
    }

    private MockHttpServletRequest request(String method, String uri, String remoteAddr) {
        MockHttpServletRequest request = new MockHttpServletRequest(method, uri);
        request.setRemoteAddr(remoteAddr);
        return request;
    }
}
