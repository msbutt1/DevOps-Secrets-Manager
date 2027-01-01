use crate::api::client::ApiError;
use crate::api::ApiClient;
use crate::config::TokenStore;
use anyhow::{Context, Result};

pub async fn execute(client: &ApiClient) -> Result<()> {
    sign_out(client, TokenStore::clear).await?;
    println!("Successfully logged out!");
    Ok(())
}

async fn sign_out(client: &ApiClient, clear_tokens: impl FnOnce() -> Result<()>) -> Result<()> {
    let revocation = client.logout().await;
    clear_tokens()?;

    let context = match &revocation {
        Err(ApiError::Api {
            status: 503, code, ..
        }) if code == "audit_unavailable" => {
            "Signed out locally. The server session remains active"
        }
        _ => "Signed out locally. Could not confirm server revocation",
    };
    revocation.context(context)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::Tokens;
    use wiremock::matchers::{body_json, method, path};
    use wiremock::{Mock, MockServer, ResponseTemplate};

    #[tokio::test]
    async fn logout_clears_local_tokens_and_reports_server_failure() {
        for (status, code, message) in [
            (
                503,
                "audit_unavailable",
                "The server session remains active",
            ),
            (
                500,
                "outcome_unknown",
                "Could not confirm server revocation",
            ),
        ] {
            let server = MockServer::start().await;
            Mock::given(method("POST"))
                .and(path("/auth/logout"))
                .and(body_json(
                    serde_json::json!({"refresh_token": "test-refresh"}),
                ))
                .respond_with(
                    ResponseTemplate::new(status).set_body_json(serde_json::json!({"error": code})),
                )
                .expect(1)
                .mount(&server)
                .await;
            let client = ApiClient::with_tokens(
                server.uri(),
                Tokens {
                    access_token: "test-access".into(),
                    refresh_token: "test-refresh".into(),
                    api_url: Some(server.uri()),
                },
            );
            let mut cleared = false;
            let err = sign_out(&client, || {
                cleared = true;
                Ok(())
            })
            .await
            .unwrap_err();
            assert!(cleared);
            assert_eq!(err.to_string(), format!("Signed out locally. {message}"));
            assert!(matches!(
                err.downcast_ref::<ApiError>(),
                Some(ApiError::Api { status: actual, code: actual_code, .. })
                    if *actual == status && actual_code == code
            ));
        }
    }
}
