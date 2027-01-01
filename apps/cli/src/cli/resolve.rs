use crate::api::client::{ApiError, Environment, Vault, MFA_SETUP};
use crate::api::ApiClient;
use anyhow::{bail, Context, Result};

/// Explains why a vault may be missing from the unscoped list.
pub(super) async fn check_blocked_teams(client: &ApiClient) -> Result<()> {
    let teams = client.blocked_team_names().await?;
    if !teams.is_empty() {
        bail!(
            "Vaults from these teams are hidden until you set up two-factor login: {}. {MFA_SETUP}",
            teams.join(", ")
        );
    }
    Ok(())
}

/// Resolves a vault name while allowing commands to pass IDs directly to the API.
pub async fn with_vault_id<T, F>(
    client: &ApiClient,
    name_or_id: &str,
    request: impl FnOnce(String) -> F,
) -> Result<T>
where
    F: std::future::Future<Output = Result<T, ApiError>>,
{
    if let Some(vault) = client.find_vault_by_name(name_or_id).await? {
        return Ok(request(vault.id).await?);
    }

    let result = request(name_or_id.to_owned()).await;
    if matches!(
        &result,
        Err(ApiError::Api {
            status: 400 | 404,
            ..
        })
    ) {
        check_blocked_teams(client).await?;
    }
    Ok(result?)
}

/// Finds a vault by name, or by ID when no vault has that name.
pub async fn vault(client: &ApiClient, name_or_id: &str) -> Result<Vault> {
    let vaults = client.list_vaults().await?;
    let found = vaults
        .iter()
        .find(|v| v.name == name_or_id)
        .or_else(|| vaults.iter().find(|v| v.id == name_or_id));
    if let Some(vault) = found {
        return Ok(vault.clone());
    }
    check_blocked_teams(client).await?;
    bail!("Vault '{name_or_id}' not found (or you have no access to it)")
}

/// Finds an environment by name inside a vault given by name or ID.
pub async fn environment(
    client: &ApiClient,
    vault_name_or_id: &str,
    env_name: &str,
) -> Result<(Vault, Environment)> {
    let vault = vault(client, vault_name_or_id).await?;
    let env = client
        .find_environment_by_name(&vault.id, env_name)
        .await?
        .with_context(|| {
            format!(
                "Environment '{env_name}' not found in vault '{}'",
                vault.name
            )
        })?;
    Ok((vault, env))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::Tokens;
    use crate::utils::OutputFormat;
    use wiremock::matchers::{header, method, path};
    use wiremock::{Mock, MockServer, ResponseTemplate};

    fn client(server: &MockServer) -> ApiClient {
        ApiClient::with_tokens(
            server.uri(),
            Tokens {
                access_token: "test-access".into(),
                refresh_token: "test-refresh".into(),
                api_url: Some(server.uri()),
            },
        )
    }

    #[tokio::test]
    async fn missing_vaults_explain_enrollment_for_blocked_teams() {
        let server = MockServer::start().await;
        Mock::given(method("GET"))
            .and(path("/vaults"))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!([])))
            .expect(3)
            .mount(&server)
            .await;
        Mock::given(method("GET"))
            .and(path("/orgs"))
            .and(header("authorization", "Bearer test-access"))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!([
                {"id": "t1", "name": "Acme", "role": "viewer", "require_mfa": true, "mfa_blocked": true},
                {"id": "t2", "name": "Beta", "role": "developer", "require_mfa": true, "mfa_blocked": true},
                {"id": "t3", "name": "Available", "role": "owner", "require_mfa": true, "mfa_blocked": false}
            ])))
            .expect(3)
            .mount(&server)
            .await;

        let client = client(&server);
        let by_name = vault(&client, "payments").await.unwrap_err();
        let by_id = vault(&client, "cc3230f2-4f49-4d2d-834b-c4b631811152")
            .await
            .unwrap_err();
        let empty_list = crate::cli::vault::list(&client, OutputFormat::Json)
            .await
            .unwrap_err();
        for err in [by_name, by_id, empty_list] {
            let message = err.to_string();
            assert!(message.contains("Acme, Beta"), "{err}");
            assert!(message.contains("console under account Settings"), "{err}");
            assert!(!message.contains("Available"), "{err}");
        }
    }

    #[tokio::test]
    async fn ordinary_vault_lookup_prefers_names_and_keeps_the_missing_vault_error() {
        let server = MockServer::start().await;
        Mock::given(method("GET"))
            .and(path("/vaults"))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!([
                {"id": "v1", "name": "payments", "created_at": "2026-01-01T00:00:00Z"},
                {"id": "v2", "name": "v1", "created_at": "2026-01-01T00:00:00Z"}
            ])))
            .expect(3)
            .mount(&server)
            .await;
        Mock::given(method("GET"))
            .and(path("/orgs"))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!([
                {"id": "t1", "name": "Legacy", "role": "viewer"}
            ])))
            .expect(1)
            .mount(&server)
            .await;

        let client = client(&server);
        assert_eq!(vault(&client, "v1").await.unwrap().id, "v2");
        assert_eq!(vault(&client, "v2").await.unwrap().id, "v2");
        let err = vault(&client, "missing").await.unwrap_err();
        assert_eq!(
            err.to_string(),
            "Vault 'missing' not found (or you have no access to it)"
        );
    }

    #[tokio::test]
    async fn direct_vault_requests_keep_server_resolution_and_explain_missing_names() {
        let server = MockServer::start().await;
        Mock::given(method("GET"))
            .and(path("/vaults"))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!([])))
            .expect(2)
            .mount(&server)
            .await;
        Mock::given(method("GET"))
            .and(path("/vaults/CC3230F2-4F49-4D2D-834B-C4B631811152/envs"))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!([])))
            .expect(1)
            .mount(&server)
            .await;
        Mock::given(method("GET"))
            .and(path("/vaults/payments/envs"))
            .respond_with(ResponseTemplate::new(400))
            .expect(1)
            .mount(&server)
            .await;
        Mock::given(method("GET"))
            .and(path("/orgs"))
            .respond_with(ResponseTemplate::new(200).set_body_json(serde_json::json!([
                {"name": "Acme", "mfa_blocked": true}
            ])))
            .expect(1)
            .mount(&server)
            .await;

        let client = client(&server);
        crate::cli::env::list(
            &client,
            "CC3230F2-4F49-4D2D-834B-C4B631811152",
            OutputFormat::Json,
        )
        .await
        .unwrap();
        let err = crate::cli::env::list(&client, "payments", OutputFormat::Json)
            .await
            .unwrap_err();
        assert!(format!("{err:#}").contains("Acme. Turn on two-factor login"));
    }
}
