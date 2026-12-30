use crate::api::client::ApiError;
use crate::api::ApiClient;
use crate::config::{Settings, TokenStore};
use anyhow::Result;

pub async fn execute(
    client: &ApiClient,
    email_arg: Option<String>,
    password_arg: Option<String>,
    code_arg: Option<String>,
    save_api_url: bool,
) -> Result<()> {
    println!("DevOps Secrets Manager - Login");
    println!();

    let email = if let Some(e) = email_arg {
        e
    } else {
        print!("Email: ");
        use std::io::{self, Write};
        io::stdout().flush()?;

        let mut email = String::new();
        io::stdin().read_line(&mut email)?;
        email.trim().to_string()
    };

    let password = if let Some(p) = password_arg {
        p
    } else {
        rpassword::prompt_password("Password: ")?
    };

    println!();
    println!("Authenticating with {}...", client.base_url());

    // The first attempt never carries a code: the API says when one is needed
    let tokens = match client.login(&email, &password, None).await {
        Err(ApiError::MfaRequired(_)) => {
            let code = second_factor(code_arg)?;
            client.login(&email, &password, Some(&code)).await?
        }
        result => result?,
    };

    // Save tokens to secure storage
    TokenStore::save(&tokens)?;

    if save_api_url {
        let settings = Settings {
            api_url: Some(client.base_url().to_string()),
        };
        settings.save()?;
        println!("Saved {} as the default API URL.", client.base_url());
    }

    println!("Successfully logged in!");
    Ok(())
}

/// The code from --code, else SECRETS_MFA_CODE, else a prompt.
fn second_factor(code_arg: Option<String>) -> Result<String> {
    let given = code_arg
        .or_else(|| std::env::var("SECRETS_MFA_CODE").ok())
        .map(|c| c.trim().to_string())
        .filter(|c| !c.is_empty());
    if let Some(code) = given {
        return Ok(code);
    }

    print!("Two-factor code (or a recovery code): ");
    use std::io::{self, Write};
    io::stdout().flush()?;
    let mut code = String::new();
    io::stdin().read_line(&mut code)?;
    let code = code.trim().to_string();
    if code.is_empty() {
        anyhow::bail!("This account needs a two-factor code: use --code or SECRETS_MFA_CODE");
    }
    Ok(code)
}
